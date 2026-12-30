// Package plusvibe implements the opt-in API Hub text-only RUB relay.
package plusvibe

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/shopspring/decimal"
)

const (
	Model = "deepseek-v4.1-flash-1214"
	pin   = Model + ":garnet"
	base  = "https://plusvibeapi.ru/v1"
	// 1 quota = 10^-8 RUB. A kopeck per million is one quota per token.
	units        = 100_000_000
	contextLimit = 600_000
)

type rates struct {
	Input  int `json:"input"`
	Output int `json:"output"`
	Read   int `json:"cache_read"`
	Write  int `json:"cache_write"`
}

type policy struct {
	Version   string `json:"version"`
	Retail    rates  `json:"kopecks_per_million"`
	Margin    int    `json:"min_margin_bps"`
	Overhead  *int   `json:"purchase_overhead_bps"`
	Daily     int    `json:"daily_rub"`
	PerCall   int    `json:"per_call_rub"`
	MaxOutput uint   `json:"max_output"`
	UserID    int    `json:"user_id"`
	TokenID   int    `json:"token_id"`
}

type quote struct {
	Policy  policy
	Buy     rates
	Checked time.Time
	Route   string
}

type Relay struct {
	config  policy
	key     string
	client  *http.Client
	current atomic.Pointer[quote]
}

var badPrice = errors.New("unavailable or unsafe PlusVibe price")

func (p policy) valid() bool {
	return regexp.MustCompile(`^[A-Za-z0-9._-]{1,48}$`).MatchString(p.Version) &&
		p.UserID > 0 && p.TokenID > 0 &&
		p.Margin > 0 && p.Margin < 10000 &&
		p.Overhead != nil && *p.Overhead >= 0 && *p.Overhead <= 10000 &&
		p.Daily >= p.PerCall && p.Daily <= 1000000 &&
		p.PerCall > 0 && p.PerCall <= common.MaxQuota/units &&
		p.MaxOutput > 0 && p.MaxOutput <= 393216 &&
		min(p.Retail.Input, p.Retail.Output, p.Retail.Read, p.Retail.Write) > 0 &&
		max(p.Retail.Input, p.Retail.Output, p.Retail.Read, p.Retail.Write) <= common.MaxQuota
}

// Start requires a dedicated, closed loopback instance. It must not be run
// alongside legacy wallet spenders or change the denomination of existing funds.
func Start(ctx context.Context, path string) (*Relay, error) {
	if strconv.IntSize != 64 || !common.HubRelayPrivacy || common.RedisEnabled || common.BatchUpdateEnabled ||
		os.Getenv("BATCH_UPDATE_ENABLED") == "true" || common.RegisterEnabled || os.Getenv("HOST") != "127.0.0.1" ||
		common.TLSInsecureSkipVerify || common.QuotaPerUnit != units || operation_setting.GetQuotaDisplayType() != "CUSTOM" ||
		operation_setting.GetCurrencySymbol() != "₽" || operation_setting.GetGeneralSetting().CustomCurrencyExchangeRate != 1 {
		return nil, errors.New("PlusVibe requires a private, exclusive loopback RUB gateway")
	}
	var p policy
	data, err := os.ReadFile(path)
	if err != nil || common.Unmarshal(data, &p) != nil || !p.valid() {
		return nil, errors.New("invalid PlusVibe policy")
	}
	dir := os.Getenv("CREDENTIALS_DIRECTORY")
	if !filepath.IsAbs(dir) {
		return nil, errors.New("missing PlusVibe credential directory")
	}
	keyFile := filepath.Join(dir, "plusvibe")
	info, err := os.Lstat(keyFile)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 4096 {
		return nil, errors.New("unsafe PlusVibe credential")
	}
	raw, err := os.ReadFile(keyFile)
	key := strings.TrimSpace(string(raw))
	if err != nil || len(key) < 16 || len(key) > 4096 || !regexp.MustCompile(`^[A-Za-z0-9._~-]+$`).MatchString(key) {
		return nil, errors.New("invalid PlusVibe credential")
	}
	if err = model.DB.AutoMigrate(&model.HubCharge{}); err != nil {
		return nil, err
	}
	r := &Relay{config: p, key: key, client: &http.Client{
		Transport:     &http.Transport{ResponseHeaderTimeout: 45 * time.Second, IdleConnTimeout: 70 * time.Second},
		Timeout:       100 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for ctx.Err() == nil {
			if err := r.refresh(ctx); err != nil {
				common.SysError(common.LogText("PlusVibe pricing unavailable; relay paused"))
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return r, nil
}

func (r *Relay) request(ctx context.Context, method, path string, body []byte, stream bool) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, base+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+r.key)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if stream {
		req.Header.Set("Accept", "text/event-stream")
	}
	return r.client.Do(req)
}

func (r *Relay) refresh(parent context.Context) (err error) {
	defer func() {
		if err != nil {
			r.current.Store(nil)
		}
	}()
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	checked := time.Now()
	res, err := r.request(ctx, "GET", "/pricing", nil, false)
	if err != nil {
		return badPrice
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || res.Header.Get("Age") != "" && res.Header.Get("Age") != "0" {
		return badPrice
	}
	if date, e := http.ParseTime(res.Header.Get("Date")); e != nil || checked.Sub(date).Abs() > 30*time.Second {
		return badPrice
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil || len(body) >= 4<<20 {
		return badPrice
	}
	buy, err := r.config.purchase(body)
	if err != nil {
		return err
	}
	r.current.Store(&quote{r.config, buy, checked, pin})
	return nil
}

func (p policy) purchase(data []byte) (rates, error) {
	var catalog struct {
		Currency string
		Data     []struct {
			Model    string
			Variants []map[string]common.RawMessage
		}
	}
	if common.Unmarshal(data, &catalog) != nil || catalog.Currency != "RUB" {
		return rates{}, badPrice
	}
	var buy rates
	found := false
	for _, row := range catalog.Data {
		if row.Model != Model {
			continue
		}
		if found {
			return rates{}, badPrice
		}
		for _, v := range row.Variants {
			var name, alias, address string
			_ = common.Unmarshal(v["pinAs"], &name)
			_ = common.Unmarshal(v["providerAlias"], &alias)
			if name != pin && alias != "garnet" {
				continue
			}
			// Reject new tiers, fees and ambiguous aliases until the contract is reviewed.
			if name != pin || alias != "garnet" || found || len(v) != 9 || string(v["cacheable"]) != "true" ||
				common.Unmarshal(v["addressAs"], &address) != nil || address != pin && address != Model ||
				string(v["isDefault"]) != "true" && string(v["isDefault"]) != "false" {
				return rates{}, badPrice
			}
			found = true
			for _, item := range []struct {
				key    string
				retail int
				dest   *int
			}{
				{"inputRub", p.Retail.Input, &buy.Input},
				{"outputRub", p.Retail.Output, &buy.Output},
				{"cacheReadRub", p.Retail.Read, &buy.Read},
				{"cacheWriteRub", p.Retail.Write, &buy.Write},
			} {
				raw := string(v[item.key])
				if len(raw) > 14 || strings.Trim(raw, "0123456789.") != "" {
					return rates{}, badPrice
				}
				price, err := decimal.NewFromString(raw)
				if err != nil {
					return rates{}, badPrice
				}
				cents := price.Shift(2)
				value, err := common.QuotaFromDecimalStrict(cents)
				if err != nil || value <= 0 || !cents.IsInteger() || value*(10000+*p.Overhead) > item.retail*(10000-p.Margin) {
					return rates{}, badPrice
				}
				*item.dest = value
			}
		}
		if !found {
			return rates{}, badPrice
		}
	}
	if !found {
		return rates{}, badPrice
	}
	return buy, nil
}

func (r *Relay) active(q *quote) bool {
	return q != nil && q == r.current.Load() && time.Since(q.Checked) >= 0 && time.Since(q.Checked) < 90*time.Second
}
