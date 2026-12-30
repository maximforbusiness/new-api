package plusvibe

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/MoeForge/moego/ojson"
	"github.com/shopspring/decimal"
)

var errRouteMismatch = errors.New("PlusVibe route mismatch")
var invalidResult = errors.New("PlusVibe result requires reconciliation")

type usage struct{ Input, Output, Read, Write int }

func (u usage) amount(p rates) decimal.Decimal {
	// Only called with validated, disjoint counts (<=1,048,576) and bounded rates.
	return decimal.NewFromInt(int64(u.Input)*int64(p.Input) + int64(u.Output)*int64(p.Output) + int64(u.Read)*int64(p.Read) + int64(u.Write)*int64(p.Write))
}

// Both OpenAI protocols include cached tokens in their input total. Never
// infer usage by tokenizing the output or by looking at the price charged.
func measure(raw ojson.Result, responses bool, limit, contextLimit int) (usage, error) {
	input, output := "prompt_tokens", "completion_tokens"
	if responses {
		input, output = "input_tokens", "output_tokens"
	}
	if !raw.IsObject() {
		return usage{}, invalidResult
	}
	count := func(required bool, paths ...string) int {
		n := -1
		for _, path := range paths {
			v := raw.Get(path)
			if !v.Exists() {
				continue
			}
			if v.Type != ojson.Number || len(v.Raw) > 7 || strings.Trim(v.Raw, "0123456789") != "" || v.Int() > int64(contextLimit) || n >= 0 && int64(n) != v.Int() {
				return -1
			}
			n = int(v.Int())
		}
		if n < 0 && !required {
			return 0
		}
		return n
	}
	in := count(true, input)
	out := count(true, output)
	total := count(true, "total_tokens")
	read := count(false, input+"_details.cached_tokens", "prompt_cache_hit_tokens", "cache_read_input_tokens")
	write := count(false, input+"_details.cache_write_tokens", input+"_details.cache_creation_tokens", "cache_creation_input_tokens")
	if in <= 0 || out < 0 || out > limit || read < 0 || write < 0 || read+write > in || in+out != total || total > contextLimit {
		return usage{}, invalidResult
	}
	if raw.Get("prompt_cache_miss_tokens").Exists() && count(true, "prompt_cache_miss_tokens") != in-read {
		return usage{}, invalidResult
	}
	return usage{in - read - write, out, read, write}, nil
}

func (l lane) matchesHeaders(h http.Header) bool {
	for _, item := range []struct{ key, expected string }{
		{"X-PV-Dropped-Params", ""}, {"X-Plusvibe-Route", "garnet"}, {"X-Plusvibe-Model", l.pin()},
	} {
		values := h.Values(item.key)
		if len(values) > 1 || len(values) == 1 && values[0] != item.expected {
			return false
		}
	}
	return true
}

const resultLimit = 16 << 20

// Keep the final usage event and terminator until the ledger commits. Earlier
// deltas are delivered immediately. Drain independently of a client disconnect.
func readResult(res *http.Response, w http.ResponseWriter, stream, responses bool, limit int, key string, l lane) (usage, []byte, error) {
	if res.StatusCode != 200 {
		return usage{}, nil, invalidResult
	}
	if !l.matchesHeaders(res.Header) {
		return usage{}, nil, errRouteMismatch
	}
	typ, _, _ := strings.Cut(res.Header.Get("Content-Type"), ";")
	reader := io.LimitReader(res.Body, resultLimit)
	if !stream {
		if typ != "application/json" {
			return usage{}, nil, invalidResult
		}
		data, err := io.ReadAll(reader)
		if err != nil || len(data) >= resultLimit || key != "" && bytes.Contains(data, []byte(key)) || !ojson.ValidBytes(data) {
			return usage{}, nil, invalidResult
		}
		payload, err := publicEnvelope(string(data), l)
		if err != nil {
			return usage{}, nil, err
		}
		obj := ojson.Parse(payload)
		if !validResult(obj, l) || responses && obj.Get("status").Str != "completed" || !responses && !obj.Get("choices.0.message").IsObject() {
			return usage{}, nil, invalidResult
		}
		u, err := measure(obj.Get("usage"), responses, limit, l.Context)
		return u, []byte(payload), err
	}
	if typ != "text/event-stream" {
		return usage{}, nil, invalidResult
	}
	scan := bufio.NewScanner(reader)
	scan.Buffer(nil, 1<<20)
	var final []byte
	var u usage
	var event string
	var hasChoice bool
	for scan.Scan() {
		line := scan.Text()
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		if name, ok := strings.CutPrefix(line, "event:"); ok && responses {
			event = strings.TrimSpace(name)
			continue
		}
		payload, ok := strings.CutPrefix(line, "data:")
		if !ok || key != "" && strings.Contains(line, key) {
			return usage{}, nil, invalidResult
		}
		payload = strings.TrimSpace(payload)
		if payload == "[DONE]" && !responses && final != nil && hasChoice {
			return u, append(final, "data: [DONE]\n\n"...), nil
		}
		if final != nil || !ojson.Valid(payload) {
			return usage{}, nil, invalidResult
		}
		payload, err := publicEnvelope(payload, l)
		if err != nil {
			return usage{}, nil, err
		}
		obj := ojson.Parse(payload)
		if !validResult(obj, l) {
			return usage{}, nil, invalidResult
		}
		frame := "data: " + payload + "\n\n"
		if responses {
			kind := obj.Get("type").Str
			if !strings.HasPrefix(kind, "response.") || strings.ContainsAny(kind, "\r\n") || event != "" && event != kind || kind == "response.failed" || kind == "response.incomplete" {
				return usage{}, nil, invalidResult
			}
			event = ""
			frame = "event: " + kind + "\n" + frame
			if kind == "response.completed" {
				result := obj.Get("response")
				if !validResult(result, l) || result.Get("status").Str != "completed" {
					return usage{}, nil, invalidResult
				}
				u, err := measure(result.Get("usage"), true, limit, l.Context)
				return u, []byte(frame), err
			}
		} else {
			hasChoice = hasChoice || obj.Get("choices.0.delta").IsObject()
			if value := obj.Get("usage"); value.Exists() && value.Type != ojson.Null {
				var err error
				u, err = measure(value, false, limit, l.Context)
				if err != nil {
					return usage{}, nil, err
				}
				final = []byte(frame)
				continue
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, frame)
		_ = http.NewResponseController(w).Flush()
	}
	return usage{}, nil, invalidResult
}

func validResult(obj ojson.Result, l lane) bool {
	name := obj.Get("model")
	return obj.IsObject() && obj.Get("error").Type == ojson.Null && (!name.Exists() || name.Str == l.Name)
}

// Normalize protocol metadata only. Never rewrite model names quoted in text.
func publicEnvelope(payload string, l lane) (string, error) {
	for _, path := range []string{"model", "response.model"} {
		name := ojson.Get(payload, path)
		if !name.Exists() || name.Str == l.Name {
			continue
		}
		if name.Str != l.pin() && name.Str != l.API {
			return "", errRouteMismatch
		}
		var err error
		payload, err = ojson.Set(payload, path, l.Name)
		if err != nil {
			return "", invalidResult
		}
	}
	return payload, nil
}
