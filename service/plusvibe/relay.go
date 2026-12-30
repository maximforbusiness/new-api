package plusvibe

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// Mount on a dedicated router: no second distributor, channel tests, wallet
// spenders, debug or admin endpoints are reachable on this listener.
func (r *Relay) Mount(engine *gin.Engine) {
	api := engine.Group("/v1", func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		auth := strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")
		if c.Request.URL.RawQuery != "" || len(c.Request.Header.Values("Authorization")) != 1 || auth == c.GetHeader("Authorization") ||
			strings.TrimSpace(auth) == "" || auth == "midjourney-proxy" || strings.Contains(strings.TrimPrefix(auth, "sk-"), "-") ||
			c.GetHeader("Sec-WebSocket-Protocol") != "" || c.GetHeader("X-Api-Key") != "" || c.GetHeader("X-Goog-Api-Key") != "" || c.GetHeader("Mj-Api-Secret") != "" {
			c.AbortWithStatus(401)
		}
	}, middleware.SystemPerformanceCheck(), middleware.TokenAuth(), r.authorize)
	api.GET("/models", func(c *gin.Context) {
		q := r.current.Load()
		entries := []gin.H{}
		if r.active(q) {
			entries = append(entries, gin.H{"object": "model", "id": Model, "owned_by": "api-hub", "tariff": q.Policy.Version, "kopecks_per_million": q.Policy.Retail, "max_output": q.Policy.MaxOutput})
		}
		c.JSON(200, gin.H{"object": "list", "data": entries})
	})
	api.Use(middleware.ModelRequestRateLimit(), middleware.BodyStorageCleanup(), middleware.StatsMiddleware(), middleware.HubTextRequest)
	api.POST("/chat/completions", r.handle)
	api.POST("/responses", r.handle)
}

func (r *Relay) authorize(c *gin.Context) {
	limits, _ := common.GetContextKeyType[map[string]bool](c, constant.ContextKeyTokenModelLimit)
	if c.GetInt("id") != r.config.UserID || c.GetInt("token_id") != r.config.TokenID || c.GetBool("token_unlimited_quota") ||
		c.GetString("group") != "default" || !c.GetBool("token_model_limit_enabled") || !limits[Model] {
		c.AbortWithStatus(403)
	}
}

func reject(c *gin.Context, status int, message string) {
	if !c.Writer.Written() {
		c.AbortWithStatusJSON(status, gin.H{"error": gin.H{"message": message, "type": "hub_relay_error"}})
		return
	}
	_, _ = c.Writer.WriteString("data: {\"error\":{\"message\":\"stream interrupted; check settlement\"}}\n\n")
	c.Abort()
}

// HubTextRequest has already rejected unknown fields, duplicate keys, storage,
// tools, media and identifiers. Rebuild the supplier envelope from that subset.
func (q *quote) envelope(c *gin.Context, responses bool) ([]byte, bool, int, error) {
	var raw map[string]common.RawMessage
	if common.UnmarshalBodyReusable(c, &raw) != nil || len(raw) == 0 {
		return nil, false, 0, invalidResult
	}
	var name string
	if common.Unmarshal(raw["model"], &name) != nil || name != Model {
		return nil, false, 0, invalidResult
	}
	var stream bool
	if raw["stream"] != nil && common.Unmarshal(raw["stream"], &stream) != nil {
		return nil, false, 0, invalidResult
	}
	body := map[string]any{"model": pin, "store": false, "stream": stream, "max_price": map[string]common.RawMessage{
		"input":  common.RawMessage(decimal.New(int64(q.Buy.Input), -2).String()),
		"output": common.RawMessage(decimal.New(int64(q.Buy.Output), -2).String()),
	}}
	for _, field := range []string{"input", "messages", "instructions", "temperature", "top_p"} {
		if v := raw[field]; v != nil {
			body[field] = v
		}
	}
	field := "max_tokens"
	if responses {
		field = "max_output_tokens"
		body["reasoning"] = gin.H{"effort": "none"}
	} else {
		body["reasoning_effort"] = "none"
		if stream {
			body["stream_options"] = gin.H{"include_usage": true}
		}
		if raw["max_completion_tokens"] != nil {
			if raw[field] != nil {
				return nil, false, 0, invalidResult
			}
			field = "max_completion_tokens"
		}
	}
	var limit uint
	if common.Unmarshal(raw[field], &limit) != nil || limit == 0 || helper.ExceedsMaxTokensLimit(&limit) || limit > q.Policy.MaxOutput {
		return nil, false, 0, invalidResult
	}
	body[field] = limit
	data, err := common.Marshal(body)
	return data, stream, int(limit), err
}

func (r *Relay) handle(c *gin.Context) {
	q := r.current.Load()
	if !r.active(q) {
		reject(c, 503, "route unavailable")
		return
	}
	nonce, err := uuid.Parse(c.GetHeader("Idempotency-Key"))
	if len(c.Request.Header.Values("Idempotency-Key")) != 1 || err != nil || nonce.Version() != 4 || nonce.Variant() != uuid.RFC4122 {
		reject(c, 400, "Idempotency-Key must be a fresh UUIDv4 per operation")
		return
	}
	id := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%d:%s", q.Policy.UserID, nonce))))
	responses := c.Request.URL.Path == "/v1/responses"
	data, stream, limit, err := q.envelope(c, responses)
	if err != nil {
		reject(c, 400, "invalid model or output limit")
		return
	}
	// The declared context window is a safe upper bound even for cache writes.
	// Do not use a local prompt estimate as a financial guarantee.
	p := q.Policy.Retail
	worst := usage{Input: contextLimit, Output: limit}.amount(rates{Input: max(p.Input, p.Read, p.Write), Output: p.Output})
	reserved, err := common.QuotaFromDecimalStrict(worst)
	if err != nil || reserved > q.Policy.PerCall*units {
		reject(c, 402, "request budget exceeded")
		return
	}
	snapshot, err := common.Marshal(q)
	if err != nil {
		reject(c, 503, "no quote")
		return
	}
	hold := model.HubCharge{ID: id, UserID: q.Policy.UserID, TokenID: q.Policy.TokenID, Reserved: reserved, Quote: string(snapshot)}
	err = model.ReserveHubCharge(hold, q.Policy.Daily*units)
	if err != nil {
		switch {
		case errors.Is(err, model.ErrHubBudget):
			reject(c, 402, "insufficient available funds or daily limit")
		case errors.Is(err, model.ErrHubDuplicate):
			reject(c, 409, "operation already received; response not stored")
		default:
			reject(c, 503, "wallet unavailable")
		}
		return
	}
	c.Header("X-Hub-Tariff", q.Policy.Version)
	c.Header("X-Hub-Operation", id)
	if !r.active(q) || c.Request.Context().Err() != nil {
		release(c, id, 503)
		return
	}
	path := "/chat/completions"
	if responses {
		path = "/responses"
	}
	// One attempt only. The HTTP client has a hard deadline independent of
	// disconnect; a lost reply must not become an automatic refund or retry.
	res, err := r.request(context.Background(), "POST", path, data, stream)
	if err != nil {
		reject(c, 502, "outcome unknown; check settlement")
		return
	}
	defer res.Body.Close()
	if res.StatusCode == 422 {
		raw, e := io.ReadAll(io.LimitReader(res.Body, 16384))
		if e == nil && ojson.ValidBytes(raw) {
			for _, field := range []string{"error.type", "error.code"} {
				switch ojson.GetBytes(raw, field).Str {
				case "price_bound_no_lane", "price_ceiling_no_lane":
					r.current.CompareAndSwap(q, nil)
					release(c, id, 422)
					return
				}
			}
		}
	}
	rid := providerID(res.Header.Get("X-Plusvibe-Request-Id"))
	if rid == "" || model.BindHubPurchase(id, rid) != nil {
		reject(c, 502, "purchase reference unavailable; check settlement")
		return
	}
	u, final, err := readResult(res, c.Writer, stream, responses, limit, r.key)
	if err != nil {
		reject(c, 502, "incomplete result; check settlement")
		return
	}
	charge, clamp := common.QuotaFromDecimalChecked(u.amount(p))
	cost, costClamp := common.QuotaFromDecimalChecked(u.amount(q.Buy))
	encoded, err := common.Marshal(u)
	if clamp != nil || costClamp != nil || charge <= 0 || err != nil || !r.confirmed(rid, u, cost) ||
		model.SettleHubCharge(id, charge, cost, string(encoded)) != nil {
		r.current.CompareAndSwap(q, nil)
		reject(c, 503, "settlement pending")
		return
	}
	other := model.NewLogOther()
	other.SetPublic("tariff", q.Policy.Version)
	other.SetPublic("cache_tokens", u.Read)
	other.SetPublic("cache_write_tokens", u.Write)
	other.SetPublic("operation", id)
	other.SetPublic("kopecks_per_million", p)
	other.SetAdmin("confirmed_cost_quota", cost)
	model.RecordConsumeLog(c, hold.UserID, model.RecordConsumeLogParams{TokenId: hold.TokenID, Group: "default", ModelName: Model, PromptTokens: u.Input + u.Read + u.Write, CompletionTokens: u.Output, Quota: charge, IsStream: stream, Other: other})
	if stream {
		c.Data(200, "text/event-stream", final)
	} else {
		c.Data(200, "application/json", final)
	}
}

func release(c *gin.Context, id string, status int) {
	if model.SettleHubCharge(id, 0, 0, "") != nil {
		reject(c, 503, "settlement pending")
		return
	}
	reject(c, status, "route rejected; no charge")
}
