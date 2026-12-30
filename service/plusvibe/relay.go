package plusvibe

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"time"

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
	// Gin otherwise accepts forwarding headers from loopback by default.
	engine.ForwardedByClientIP = false
	engine.TrustedPlatform = ""
	engine.RedirectTrailingSlash = false
	r.guard.limiter.Init(time.Minute)
	engine.Use(r.guard.ingress)
	api := engine.Group("/v1", middleware.SystemPerformanceCheck(), middleware.TokenAuth(), r.guard.authenticated, r.authorize)
	api.GET("/models", func(c *gin.Context) {
		book := r.current.Load()
		entries := []gin.H{}
		if r.active(book) {
			risks, err := model.HubRouteRisks(model.DB)
			if err != nil {
				reject(c, 503, "route unavailable")
				return
			}
			for _, name := range slices.Sorted(maps.Keys(book.Quotes)) {
				q := book.Quotes[name]
				if !book.allowed(c, name) || risks[q.Route].Disputes != 0 {
					continue
				}
				entries = append(entries, gin.H{"object": "model", "id": name, "owned_by": "api-hub", "tariff": q.Policy.Version, "kopecks_per_million": q.Policy.Retail, "max_output": q.Policy.MaxOutput, "read_only": r.monitor})
			}
		}
		c.JSON(200, gin.H{"object": "list", "data": entries})
	})
	api.GET("/hub/operations/:id", r.receipt)
	api.Use(middleware.ModelRequestRateLimit(), middleware.BodyStorageCleanup(), middleware.StatsMiddleware(), middleware.HubTextRequest)
	api.POST("/chat/completions", r.handle)
	api.POST("/responses", r.handle)
}

func (b *priceBook) allowed(c *gin.Context, name string) bool {
	limits, _ := common.GetContextKeyType[map[string]bool](c, constant.ContextKeyTokenModelLimit)
	return b != nil && c.GetInt("id") > 0 && b.Buyers[c.GetInt("token_id")] == c.GetInt("id") && limits[name] && b.Policies[name].Name != ""
}

func (r *Relay) authorize(c *gin.Context) {
	if c.GetBool("token_unlimited_quota") || c.GetString("group") != "default" || common.GetContextKeyString(c, constant.ContextKeyUsingGroup) != "default" || !c.GetBool("token_model_limit_enabled") {
		c.AbortWithStatus(403)
		return
	}
	// Receipts are scoped to both IDs in SQL even when pricing is offline.
	if c.FullPath() == "/v1/hub/operations/:id" {
		b, err := loadPolicy(r.path)
		if err != nil || b.Buyers[c.GetInt("token_id")] != c.GetInt("id") {
			c.AbortWithStatus(403)
		}
		return
	}
	b := r.current.Load()
	if b == nil {
		reject(c, 503, "route unavailable")
		return
	}
	for name := range b.Policies {
		if b.allowed(c, name) {
			return
		}
	}
	c.AbortWithStatus(403)
}

func (r *Relay) receipt(c *gin.Context) {
	if !operationID.MatchString(c.Param("id")) {
		c.AbortWithStatus(404)
		return
	}
	h, err := model.HubReceipt(c.GetInt("id"), c.GetInt("token_id"), c.Param("id"))
	if err != nil {
		c.AbortWithStatus(404)
		return
	}
	var q quote
	var u usage
	if common.UnmarshalJsonStr(h.Quote, &q) != nil {
		c.AbortWithStatus(503)
		return
	}
	if q.Policy.Name == "" {
		q.Policy.Name = Model
	}
	if h.State == "settled" && common.UnmarshalJsonStr(h.Usage, &u) != nil {
		c.AbortWithStatus(503)
		return
	}
	held := 0
	if h.State == "held" || h.State == "disputed" {
		held = h.Reserved
	}
	c.JSON(200, gin.H{"id": h.ID, "state": h.State, "model": q.Policy.Name, "tariff": q.Policy.Version, "usage": u, "held_rub": decimal.New(int64(held), -8).StringFixed(8), "charged_rub": decimal.New(int64(h.Charge), -8).StringFixed(8)})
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
	if common.Unmarshal(raw["model"], &name) != nil || name != q.Policy.Name {
		return nil, false, 0, invalidResult
	}
	var stream bool
	if raw["stream"] != nil && common.Unmarshal(raw["stream"], &stream) != nil {
		return nil, false, 0, invalidResult
	}
	body := map[string]any{"model": q.Route, "store": false, "stream": stream, "max_price": map[string]common.RawMessage{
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
	book := r.current.Load()
	if r.monitor || !r.active(book) {
		reject(c, 503, "route unavailable")
		return
	}
	var request struct {
		Model string `json:"model"`
	}
	if common.UnmarshalBodyReusable(c, &request) != nil || !book.allowed(c, request.Model) {
		reject(c, 403, "model unavailable")
		return
	}
	offer := book.Quotes[request.Model]
	if offer == nil {
		reject(c, 503, "route unavailable")
		return
	}
	q := *offer
	q.Policy.UserID = c.GetInt("id")
	q.Policy.TokenID = c.GetInt("token_id")
	lane := lanes[q.Policy.Name]
	if expected := c.Request.Header.Values("X-Hub-Tariff"); len(expected) > 1 || len(expected) == 1 && expected[0] != q.Policy.Version {
		reject(c, 409, "tariff changed")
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
	if len(data) > maxEnvelopeBytes {
		reject(c, 413, "request too large")
		return
	}
	if err != nil {
		reject(c, 400, "invalid model or output limit or request size")
		return
	}
	// The declared context window is a safe upper bound even for cache writes.
	// Do not use a local prompt estimate as a financial guarantee.
	p := q.Policy.Retail
	worst := usage{Input: lane.Context, Output: limit}.amount(rates{Input: max(p.Input, p.Read, p.Write), Output: p.Output})
	reserved, err := common.QuotaFromDecimalStrict(worst)
	if err != nil || reserved > q.Policy.PerCall*units {
		reject(c, 402, "request budget exceeded")
		return
	}
	q.Stream = stream
	snapshot, err := common.Marshal(q)
	if err != nil {
		reject(c, 503, "no quote")
		return
	}
	hold := model.HubCharge{ID: id, UserID: q.Policy.UserID, TokenID: q.Policy.TokenID, Reserved: reserved, Quote: string(snapshot)}
	err = model.ReserveHubCharge(hold, q.Policy.Daily*units, q.Policy.GlobalDaily*units, q.Policy.RoutePending*units, book.budgets[q.Policy.TokenID])
	if err != nil {
		switch {
		case errors.Is(err, model.ErrHubRouteBusy):
			r.guard.throttle(c, 1)
		case errors.Is(err, model.ErrHubKeyLimit):
			reject(c, 402, "key budget exceeded or session inactive")
		case errors.Is(err, model.ErrHubExposure), errors.Is(err, model.ErrHubRouteRisk):
			r.guard.budgetStops.Add(1)
			reject(c, 503, "route unavailable")
		case errors.Is(err, model.ErrHubBudget):
			reject(c, 402, "insufficient available funds or daily limit")
		case errors.Is(err, model.ErrHubDuplicate):
			c.Header("X-Hub-Operation", id)
			reject(c, 409, "operation already received; response not stored")
		default:
			reject(c, 503, "wallet unavailable")
		}
		return
	}
	c.Header("X-Hub-Tariff", q.Policy.Version)
	c.Header("X-Hub-Operation", id)
	current := r.current.Load()
	if !r.active(current) || current.Quotes[request.Model] != offer || c.Request.Context().Err() != nil {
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
					// Only remove the rejected quote; other models and in-flight
					// admissions on unchanged quotes remain valid.
					for current := r.current.Load(); current != nil && current.Quotes[request.Model] == offer; current = r.current.Load() {
						next := *current
						next.Quotes = maps.Clone(current.Quotes)
						delete(next.Quotes, request.Model)
						if r.current.CompareAndSwap(current, &next) {
							break
						}
					}
					release(c, id, 422)
					return
				}
			}
		}
	}
	rid := providerID(res.Header.Get("X-Plusvibe-Request-Id"))
	if rid == "" {
		if res.StatusCode == 200 && !lane.matchesHeaders(res.Header) {
			r.dispute(id)
		}
		reject(c, 502, "purchase reference unavailable; check settlement")
		return
	}
	if model.BindHubPurchase(id, rid) != nil {
		r.dispute(id)
		reject(c, 502, "purchase reference unavailable; check settlement")
		return
	}
	u, final, err := readResult(res, c.Writer, stream, responses, limit, r.key, lane)
	if err != nil {
		if errors.Is(err, errRouteMismatch) {
			r.dispute(id)
		}
		reject(c, 502, "incomplete result; check settlement")
		return
	}
	encoded, err := common.Marshal(u)
	if err != nil || model.StageHubUsage(id, rid, string(encoded)) != nil {
		r.dispute(id)
		reject(c, 503, "settlement pending")
		return
	}
	if !r.finish(context.Background(), c, id, rid, q, u, string(encoded), false) {
		reject(c, 503, "settlement pending")
		return
	}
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
