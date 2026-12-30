package plusvibe

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const variant = `{"pinAs":"` + pin + `","addressAs":"` + Model + `","providerAlias":"garnet","inputRub":3,"outputRub":12,"cacheReadRub":0.3,"cacheWriteRub":3,"cacheable":true,"isDefault":true}`
const pricing = `{"currency":"RUB","data":[{"model":"` + Model + `","variants":[` + variant + `]}]}`
const chat = `{"model":"` + Model + `","messages":[{"role":"user","content":"fixture-prompt"}],"max_tokens":128,"temperature":0}`
const responses = `{"model":"` + Model + `","input":"fixture-prompt","max_output_tokens":128}`
const chatUsage = `{"prompt_tokens":16,"completion_tokens":1,"total_tokens":17}`
const responseBody = `{"status":"completed","output":[{}],"usage":{"input_tokens":16,"output_tokens":1,"total_tokens":17,"input_tokens_details":{"cached_tokens":4,"cache_write_tokens":2}}}`
const chatBody = `{"choices":[{"message":{"content":"fixture-output"}}],"usage":` + chatUsage + `}`
const chatStream = "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: {\"choices\":[],\"usage\":" + chatUsage + "}\n\ndata: [DONE]\n\n"

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func fixtureKey(label string) string {
	return label + strings.Repeat("0", 48-len(label))
}

func samplePolicy() policy {
	return policy{Version: "trial-a", Retail: rates{500, 2000, 50, 500}, Margin: 3500, Overhead: common.GetPointer(500), Daily: 10, GlobalDaily: 20, RoutePending: 12, PerCall: 4, MaxOutput: 128, UserID: 1, TokenID: 1, Name: Model}
}

func TestAccountPricing(t *testing.T) {
	p := samplePolicy()
	require.True(t, p.valid())
	buy, err := p.purchase([]byte(pricing))
	require.NoError(t, err)
	assert.Equal(t, rates{300, 1200, 30, 300}, buy)
	for _, replace := range [][2]string{{"RUB", "USD"}, {pin, Model + ":other"}, {variant, variant + "," + variant}, {"0.3", "0.31"}, {"0.3", "0"}, {"0.3", "0.301"}, {`"cacheWriteRub":3`, `"cacheWriteRub":4`}, {`"inputRub":3`, `"inputRub":3.1`}, {`"outputRub":12`, `"outputRub":13`}, {`"outputRub":12`, `"outputRub":1e30`}, {`"cacheable":true`, `"cacheable":true,"contextTiers":[]`}} {
		_, err = p.purchase([]byte(strings.Replace(pricing, replace[0], replace[1], 1)))
		assert.Error(t, err, replace[1])
	}
	for _, raw := range []string{`{}`, `{"prompt_tokens":1,"completion_tokens":-1,"total_tokens":0}`, `{"prompt_tokens":1,"completion_tokens":2,"total_tokens":2}`, `{"prompt_tokens":18446744073709551615,"completion_tokens":1,"total_tokens":0}`, `{"prompt_tokens":2,"completion_tokens":129,"total_tokens":131}`, `{"prompt_tokens":2,"completion_tokens":1,"total_tokens":3,"prompt_tokens_details":{"cached_tokens":3}}`} {
		_, err := measure(ojson.Parse(raw), false, 128, contextLimit)
		assert.Error(t, err, raw)
	}
}

func TestCustomerBudgets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "policy")
	config := samplePolicy()
	config.Name, config.UserID, config.TokenID = "", 0, 0
	config.Customers = []customer{{UserID: 1, TokenID: 2}}
	base, err := common.Marshal(config)
	require.NoError(t, err)
	for _, budget := range []string{
		`null`, `{}`, `{"hour_rub":0}`, `{"month_rub":1000001}`,
		`{"day_rub":1,"hour_rub":null}`, `{"day_rub":1,"hour_rbu":1}`,
		`{"hour_rub":2,"hour_rub":10}`, `{"session":{"rub":1,"start_unix":100,"end_unix":100}}`,
	} {
		data := strings.Replace(string(base), `"token_id":2`, `"token_id":2,"budget":`+budget, 1)
		require.NoError(t, os.WriteFile(path, []byte(data), 0600))
		_, err := loadPolicy(path)
		assert.Error(t, err, budget)
	}
	const valid = `{"hour_rub":2,"day_rub":4,"month_rub":8,"session":{"rub":5,"start_unix":100,"end_unix":200}}`
	data := strings.Replace(string(base), `"token_id":2`, `"token_id":2,"budget":`+valid, 1)
	require.NoError(t, os.WriteFile(path, []byte(data), 0600))
	book, err := loadPolicy(path)
	require.NoError(t, err)
	assert.Equal(t, model.HubKeyLimits{Hour: 2 * units, Day: 4 * units, Month: 8 * units, Session: 5 * units, Start: 100, End: 200}, book.budgets[2])
}

func TestPrivateRelay(t *testing.T) {
	require.NoError(t, i18n.Init())
	oldRedis, oldLogEnabled := common.RedisEnabled, common.LogConsumeEnabled
	common.RedisEnabled, common.LogConsumeEnabled = false, true
	t.Cleanup(func() { common.RedisEnabled, common.LogConsumeEnabled = oldRedis, oldLogEnabled })
	oldDB, oldLog, oldPrivacy, oldExport := model.DB, model.LOG_DB, common.HubRelayPrivacy, common.DataExportEnabled
	common.HubRelayPrivacy, common.DataExportEnabled = true, false
	t.Cleanup(func() {
		model.DB, model.LOG_DB, common.HubRelayPrivacy, common.DataExportEnabled = oldDB, oldLog, oldPrivacy, oldExport
	})
	t.Setenv("SQL_DSN", "local")
	t.Setenv("LOG_SQL_DSN", "")
	oldSQLite, oldMaster := common.SQLitePath, common.IsMasterNode
	common.SQLitePath, common.IsMasterNode = ":memory:", false
	t.Cleanup(func() { common.SQLitePath, common.IsMasterNode = oldSQLite, oldMaster })
	require.NoError(t, model.InitDB())
	db := model.DB
	model.LOG_DB = db
	sql, err := db.DB()
	require.NoError(t, err)
	sql.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sql.Close()) })
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.HubCharge{}, &model.Log{}, &model.Option{}))
	require.NoError(t, db.Create(&model.Option{Key: "QuotaPerUnit", Value: "100000000"}).Error)
	expires := time.Now().Add(time.Hour).Unix()
	require.NoError(t, db.Create(&model.User{Username: "synthetic", Quota: 20 * units, Group: "default"}).Error)
	require.NoError(t, db.Create(&model.Token{UserId: 1, ExpiredTime: expires, Key: fixtureKey("privateclient"), RemainQuota: 20 * units, ModelLimitsEnabled: true, ModelLimits: Model}).Error)
	var calls int
	var rid string
	var historyMismatch, historyDown bool
	code, reply, price := 200, chatBody, pricing
	r := &Relay{path: filepath.Join(t.TempDir(), "policy"), key: "synthetic-supplier-key"}
	config := samplePolicy()
	config.Name = ""
	rawPolicy, err := common.Marshal(config)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(r.path, rawPolicy, 0600))
	r.client = &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		assert.Equal(t, "https://plusvibeapi.ru", req.URL.Scheme+"://"+req.URL.Host)
		if req.URL.Path != "/v1/generations" {
			assert.Empty(t, req.URL.RawQuery)
		}
		assert.Equal(t, "Bearer "+r.key, req.Header.Get("Authorization"))
		assert.Empty(t, req.Header.Get("X-Forwarded-For"))
		assert.Empty(t, req.Header.Get("Idempotency-Key"))
		h := http.Header{"Date": {time.Now().UTC().Format(http.TimeFormat)}, "Content-Type": {"application/json"}}
		if req.URL.Path == "/v1/generations" {
			assert.Equal(t, "GET", req.Method)
			require.Equal(t, "request_id="+rid, req.URL.RawQuery)
			if historyDown {
				return nil, errors.New("unavailable history")
			}
			cost := "0.00006"
			if strings.Contains(reply, "cached_tokens") {
				cost = "0.0000492"
			}
			if historyMismatch {
				cost = "0.01"
			}
			result := `{"data":[{"request_id":"` + rid + `","status":"completed","model":"` + Model + `","address_as":"` + pin + `","route":"garnet","prompt_tokens":16,"completion_tokens":1,"total_tokens":17,"cost_rub":` + cost + `}]}`
			return &http.Response{Header: h, StatusCode: 200, Body: io.NopCloser(strings.NewReader(result))}, nil
		}
		if req.Method == "GET" {
			assert.Equal(t, "/v1/pricing", req.URL.Path)
			return &http.Response{Header: h, StatusCode: 200, Body: io.NopCloser(strings.NewReader(price))}, nil
		}
		calls++
		rid = uuid.NewString()
		h.Set("X-Plusvibe-Request-Id", rid)
		data, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		obj := ojson.ParseBytes(data)
		assert.Equal(t, pin, obj.Get("model").Str)
		assert.Equal(t, "false", obj.Get("store").Raw)
		assert.Equal(t, "3", obj.Get("max_price.input").Raw)
		assert.Equal(t, "12", obj.Get("max_price.output").Raw)
		if req.URL.Path == "/v1/chat/completions" {
			assert.Equal(t, "0", obj.Get("temperature").Raw)
			assert.Equal(t, "128", obj.Get("max_tokens").Raw)
			if obj.Get("stream").Bool() {
				assert.True(t, obj.Get("stream_options.include_usage").Bool())
			}
		} else {
			assert.Equal(t, "/v1/responses", req.URL.Path)
			assert.Equal(t, "128", obj.Get("max_output_tokens").Raw)
		}
		if obj.Get("stream").Bool() {
			h.Set("Content-Type", "text/event-stream")
		}
		if code == 0 {
			return nil, errors.New("fixture-timeout")
		}
		// A price withdrawal after acceptance must not change settlement.
		if code == 200 && !historyDown && !historyMismatch {
			r.current.Store(nil)
		}
		return &http.Response{Header: h, StatusCode: code, Body: io.NopCloser(strings.NewReader(reply))}, nil
	})}
	engine := gin.New()
	engine.Use(middleware.RequestId())
	r.Mount(engine)
	client, expected := fixtureKey("privateclient"), ""
	send := func(payload, id string) *httptest.ResponseRecorder {
		path := "/v1/chat/completions"
		if strings.Contains(payload, `"input"`) {
			path = "/v1/responses"
		}
		req := httptest.NewRequest("POST", path, strings.NewReader(payload))
		req.Header.Set("Authorization", "Bearer sk-"+client)
		if expected != "" {
			req.Header.Set("X-Hub-Tariff", expected)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Forwarded-For", "192.0.2.1")
		req.Header.Set("Idempotency-Key", id)
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		return w
	}
	require.NoError(t, r.refresh(t.Context()))
	r.current.Load().Checked = time.Now().Add(-2 * time.Minute)
	assert.Equal(t, 503, send(chat, uuid.NewString()).Code)
	require.NoError(t, r.refresh(t.Context()))
	price = "{}"
	require.Error(t, r.refresh(t.Context()))
	assert.Equal(t, 503, send(chat, uuid.NewString()).Code)
	price = pricing
	require.NoError(t, r.refresh(t.Context()))
	assert.Equal(t, 400, send(chat, "").Code)
	for _, tc := range []struct {
		key    string
		status int
	}{
		{"", 401}, {"expired", 401}, {"permanent", 401}, {"revoked", 401},
		{"noaccess", 403}, {"unlimited", 403}, {"privateclient", 200},
	} {
		if tc.key != "" && tc.status != 200 {
			tok := model.Token{UserId: 1, ExpiredTime: expires, Key: fixtureKey(tc.key), RemainQuota: 10 * units, ModelLimitsEnabled: true, ModelLimits: Model}
			switch tc.key {
			case "expired":
				tok.ExpiredTime = 1
			case "permanent":
				tok.ExpiredTime = -1
			case "revoked":
				tok.Status = common.TokenStatusDisabled
			case "unlimited":
				tok.UnlimitedQuota = true
			case "noaccess":
				tok.ModelLimits = "other"
			}
			require.NoError(t, db.Create(&tok).Error)
		}
		req := httptest.NewRequest("GET", "/v1/models", nil)
		if tc.key != "" {
			req.Header.Set("Authorization", "Bearer sk-"+fixtureKey(tc.key))
		}
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		assert.Equal(t, tc.status, w.Code)
		if tc.status == 200 {
			assert.Contains(t, w.Body.String(), "trial-a")
			assert.NotContains(t, w.Body.String(), "garnet")
		}
	}

	for _, v := range []string{"-1", "0", "null", "1.5", "129", "18446744073709551615", `128,"max_tokens":1`, `128,"max_completion_tokens":1`, `128,"max_price":8`, `128,"store":true`, `128,"metadata":{}`, `128,"tools":[]`} {
		assert.Equal(t, 400, send(strings.Replace(chat, "128", v, 1), uuid.NewString()).Code, v)
	}
	assert.Zero(t, calls)
	for _, tc := range []struct {
		payload, result string
		want            int
	}{
		{chat, chatBody, 10000}, {responses, responseBody, 8200},
		{strings.Replace(chat, "{", `{"stream":true,`, 1), chatStream, 10000},
		{strings.Replace(responses, "{", `{"stream":true,`, 1), "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":" + responseBody + "}\n\n", 8200},
	} {
		require.NoError(t, r.refresh(t.Context()))
		reply = tc.result
		id := uuid.NewString()
		w := send(tc.payload, id)
		require.Equal(t, 200, w.Code, w.Body.String())
		assert.Equal(t, reply, w.Body.String())
		assert.True(t, strings.HasPrefix(w.Header().Get("X-Hub-Tariff"), "trial-a-"))
		var h model.HubCharge
		require.NoError(t, db.Where("id = ?", w.Header().Get("X-Hub-Operation")).First(&h).Error)
		assert.Equal(t, tc.want, h.Charge)
		assert.Equal(t, tc.want*6/10, h.ConfirmedCost)
		assert.Equal(t, "settled", h.State)
		assert.NotContains(t, h.Quote, "fixture-")
		require.NoError(t, r.refresh(t.Context()))
		assert.Equal(t, 409, send(tc.payload, id).Code)
	}
	code, reply = 422, `{"error":{"message":"fixture-failure","type":"price_bound_no_lane"}}`
	w := send(chat, uuid.NewString())
	assert.Equal(t, 422, w.Code)
	require.NotNil(t, r.current.Load())
	assert.NotContains(t, r.current.Load().Quotes, Model)
	assert.NotContains(t, w.Body.String(), reply)
	require.NoError(t, r.refresh(t.Context()))
	code = 0
	id := uuid.NewString()
	assert.Equal(t, 502, send(chat, id).Code)
	assert.Equal(t, 409, send(chat, id).Code)
	code, reply = 200, strings.TrimSuffix(chatStream, "data: [DONE]\n\n")
	w = send(strings.Replace(chat, "{", `{"stream":true,`, 1), uuid.NewString())
	assert.Contains(t, w.Body.String(), "stream interrupted")
	assert.NotContains(t, w.Body.String(), "[DONE]")
	require.NoError(t, r.refresh(t.Context()))
	code, reply = 200, chatBody
	historyDown = true
	assert.Equal(t, 503, send(chat, uuid.NewString()).Code)
	assert.True(t, r.active(r.current.Load()))
	historyDown = false
	require.NoError(t, r.refresh(t.Context()))
	assert.Equal(t, 402, send(chat, uuid.NewString()).Code)
	assert.Equal(t, 8, calls)
	var user model.User
	var token model.Token
	require.NoError(t, db.First(&user).Error)
	require.NoError(t, db.First(&token).Error)
	assert.Equal(t, 36400, user.UsedQuota)
	assert.Equal(t, user.UsedQuota, token.UsedQuota)
	assert.Equal(t, 20*units-36400, token.RemainQuota)
	assert.Equal(t, user.Quota, token.RemainQuota)
	var logs []model.Log
	require.NoError(t, db.Find(&logs).Error)
	require.Len(t, logs, 4)
	raw, err := common.Marshal(logs)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "fixture-")
	assert.NotContains(t, string(raw), "privateclient")

	// Re-read the persisted usage after a price change, without ever replaying the POST.
	staged, err := model.PendingHubCharges("", time.Now().Unix(), true)
	require.NoError(t, err)
	require.Len(t, staged, 1)
	disputed := staged[0]
	historyMismatch = true
	assert.False(t, r.reconcile(t.Context(), disputed))
	staged, err = model.PendingHubCharges("", time.Now().Unix(), true)
	require.NoError(t, err)
	assert.Empty(t, staged) // the worker must not pick up a dispute
	disputed, err = model.HubReceipt(1, 1, disputed.ID)
	require.NoError(t, err)
	require.Equal(t, "disputed", disputed.State)
	historyMismatch = false
	require.NoError(t, db.Create(&model.User{Username: "another", AffCode: "another", Quota: 20 * units, Group: "default"}).Error)
	second := model.Token{UserId: 2, ExpiredTime: expires, Key: fixtureKey("otherbuyer"), RemainQuota: 20 * units, ModelLimitsEnabled: true, ModelLimits: Model}
	require.NoError(t, db.Create(&second).Error)
	sibling := model.Token{UserId: 1, ExpiredTime: expires, Key: fixtureKey("sibling"), RemainQuota: 20 * units, ModelLimitsEnabled: true, ModelLimits: Model}
	require.NoError(t, db.Create(&sibling).Error)
	config.Customers = []customer{{UserID: 1, TokenID: 1}, {UserID: 2, TokenID: second.Id}, {UserID: 1, TokenID: sibling.Id}}
	config.UserID, config.TokenID = 0, 0
	// Give both budgets enough headroom for another request so only
	// quarantine can block the second buyer, even after a price reload.
	config.RoutePending = 16
	config.Retail.Input = 510
	rawPolicy, err = common.Marshal(config)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(r.path, rawPolicy, 0600))
	expected = r.current.Load().Policies[Model].Version
	require.NoError(t, r.refresh(t.Context()))
	assert.Equal(t, 409, send(chat, uuid.NewString()).Code)
	expected = r.current.Load().Policies[Model].Version
	receipt := func(key string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/v1/hub/operations/"+disputed.ID, nil)
		req.Header.Set("Authorization", "Bearer sk-"+key)
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		return w
	}
	assert.Equal(t, 404, receipt(second.Key).Code)
	assert.Equal(t, 404, receipt(sibling.Key).Code)
	gotDispute := receipt(client).Body.String()
	assert.Contains(t, gotDispute, `"state":"disputed"`)
	assert.Contains(t, gotDispute, `"held_rub":"3.00256000"`)
	client = second.Key
	assert.Equal(t, 503, send(chat, uuid.NewString()).Code)
	assert.Equal(t, 8, calls)
	statusBefore := httptest.NewRecorder()
	r.control(statusBefore, httptest.NewRequest("GET", "/status", nil))
	assert.Equal(t, int64(1), ojson.Get(statusBefore.Body.String(), "route_risk").Get("deepseek-v4\\.1-flash-1214:garnet.disputes").Int())
	// A fresh relay must still see the quarantine after reloading prices.
	previous := engine
	restarted := &Relay{path: r.path, client: r.client, key: r.key}
	require.NoError(t, restarted.refresh(t.Context()))
	fresh := gin.New()
	restarted.Mount(fresh)
	engine = fresh
	assert.Equal(t, 503, send(responses, uuid.NewString()).Code)
	assert.Equal(t, 8, calls)
	// Quarantine also removes the offer from the client catalog.
	catalog := httptest.NewRequest("GET", "/v1/models", nil)
	catalog.Header.Set("Authorization", "Bearer "+client)
	catalogResult := httptest.NewRecorder()
	engine.ServeHTTP(catalogResult, catalog)
	require.Equal(t, 200, catalogResult.Code)
	assert.NotContains(t, catalogResult.Body.String(), Model)
	client = fixtureKey("privateclient")
	engine = previous
	require.NoError(t, db.Model(&disputed).Update("created_at", time.Now().Add(-reviewAge).Unix()).Error)
	recheck := httptest.NewRequest("POST", "/recheck?id="+disputed.ID, nil)
	recheck.Header.Set("X-Hub-Confirm", "/recheck:"+disputed.ID)
	resolved := httptest.NewRecorder()
	r.control(resolved, recheck)
	require.Equal(t, 204, resolved.Code)
	assert.False(t, r.reconcile(t.Context(), disputed))
	got := receipt(client)
	require.Equal(t, 200, got.Code)
	assert.Contains(t, got.Body.String(), `"charged_rub":"0.00010000"`)
	assert.NotContains(t, got.Body.String(), rid)
	assert.NotContains(t, got.Body.String(), "garnet")
	assert.Equal(t, 8, calls)
	client = second.Key
	r.monitor = true
	assert.Equal(t, 503, send(chat, id).Code)
	r.monitor = false
	w = send(chat, id) // same client nonce, independent account and daily budget
	require.Equal(t, 200, w.Code, w.Body.String())
	assert.Equal(t, 9, calls)
	another, err := model.HubReceipt(2, second.Id, w.Header().Get("X-Hub-Operation"))
	require.NoError(t, err)
	assert.Equal(t, 10160, another.Charge)
	assert.NotContains(t, another.Quote, "customers")
	require.NoError(t, db.First(&user, 1).Error)
	assert.Equal(t, 46400, user.UsedQuota)
	var unknown model.HubCharge
	require.NoError(t, db.Where("state = ? AND provider_id IS NULL", "held").Take(&unknown).Error)
	control := func(path, confirm string) int {
		req := httptest.NewRequest("POST", path, nil)
		req.Header.Set("X-Hub-Confirm", confirm)
		w := httptest.NewRecorder()
		r.control(w, req)
		return w.Code
	}
	path := "/waive?id=" + unknown.ID
	confirm := "/waive:" + unknown.ID
	assert.Equal(t, 403, control(path, ""))
	assert.Equal(t, 409, control(path, confirm))
	require.NoError(t, db.Model(&unknown).Update("created_at", time.Now().Add(-time.Hour).Unix()).Error)
	assert.Equal(t, 409, control(path, confirm))
	assert.Equal(t, 204, control("/pause", "/pause"))
	assert.Equal(t, 204, control(path, confirm))
	assert.Equal(t, 409, control(path, confirm))
	assert.Equal(t, 204, control("/reload", "/reload"))
	assert.Equal(t, 503, send(chat, uuid.NewString()).Code)
	assert.Equal(t, 204, control("/resume", "/resume"))
	assert.Equal(t, 9, calls)

	// Enforce both the declared size and actual bytes, before any supplier call.
	for _, length := range []int64{maxEnvelopeBytes + 1, -1} {
		req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(strings.Repeat(" ", maxEnvelopeBytes)+responses))
		req.ContentLength = length
		req.Header.Set("Authorization", "Bearer "+client)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", uuid.NewString())
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		require.Equal(t, 413, w.Code)
	}
	// A voluntary budget belongs to this key only and survives a reload.
	config.Customers[1].Budget = &keyBudget{Hour: common.GetPointer(3)}
	rawPolicy, err = common.Marshal(config)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(r.path, rawPolicy, 0600))
	require.NoError(t, r.refresh(t.Context()))
	w = send(responses, uuid.NewString())
	assert.Equal(t, 402, w.Code)
	assert.Contains(t, w.Body.String(), "key budget")
	assert.Empty(t, w.Header().Get("X-Hub-Operation"))
	assert.Equal(t, 9, calls)
	config.Customers[1].Budget = nil
	config.GlobalDaily = 4
	rawPolicy, err = common.Marshal(config)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(r.path, rawPolicy, 0600))
	require.NoError(t, r.refresh(t.Context()))
	expected = ""
	w = send(responses, uuid.NewString())
	assert.Equal(t, 503, w.Code)
	assert.Empty(t, w.Header().Get("X-Hub-Operation"))
	assert.Equal(t, 9, calls)
	status := httptest.NewRecorder()
	r.control(status, httptest.NewRequest("GET", "/status", nil))
	assert.Equal(t, int64(2), ojson.Get(status.Body.String(), "anti_abuse.oversized").Int())
	assert.Equal(t, int64(2), ojson.Get(status.Body.String(), "anti_abuse.exposure_stops").Int())

	// An explicit supplier model mismatch is not a temporary history outage.
	config.GlobalDaily = 20
	rawPolicy, err = common.Marshal(config)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(r.path, rawPolicy, 0600))
	require.NoError(t, r.refresh(t.Context()))
	reply = `{"model":"wrong"}`
	w = send(chat, uuid.NewString())
	require.Equal(t, 502, w.Code)
	wrong, err := model.HubReceipt(2, second.Id, w.Header().Get("X-Hub-Operation"))
	require.NoError(t, err)
	assert.Equal(t, "disputed", wrong.State)
	assert.Zero(t, wrong.Charge)
	assert.Empty(t, wrong.Usage)
	require.NoError(t, r.refresh(t.Context()))
	assert.Equal(t, 503, send(responses, uuid.NewString()).Code)
	assert.Equal(t, 10, calls)

	// A second emergency stop while resume is waiting for pricing must win.
	require.Equal(t, 204, control("/pause", "/pause"))
	original := r.client.Transport
	r.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, 204, control("/pause", "/pause"))
		return original.RoundTrip(req)
	})
	assert.Equal(t, 409, control("/resume", "/resume"))
	assert.False(t, r.active(r.current.Load()))
}

func TestHubIngress(t *testing.T) {
	oldDB := model.DB
	db, err := gorm.Open(sqlite.Open(":memory:"))
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { model.DB = oldDB; require.NoError(t, pool.Close()) })
	model.DB = db
	require.NoError(t, db.AutoMigrate(&model.HubCharge{}))
	r := &Relay{}
	engine := gin.New()
	engine.Use(middleware.RequestId())
	r.Mount(engine)
	for _, path := range []string{"/api/user/login", "/v1/messages", "/v1/models/", "/v1/realtime", "/status", "/pause"} {
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		assert.Equal(t, 404, w.Code, path)
		assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	}
	const route = "/v1/models"
	bearer := "Bearer sk-" + fixtureKey("untrusted")
	for i, header := range []string{"", "Authorization", "X-Api-Key", "X-Goog-Api-Key", "Mj-Api-Secret", "Sec-WebSocket-Protocol", "query", "suffix", "short", "cookie", ""} {
		req := httptest.NewRequest("GET", route, nil)
		req.RemoteAddr = "127.0.0.1:45671"
		req.Header.Set("X-Forwarded-For", "192.0.2."+strconv.Itoa(i+1))
		req.Header.Set("Authorization", bearer)
		switch header {
		case "":
			req.Header.Del("Authorization")
		case "query":
			req.URL.RawQuery = "key=hidden"
		case "suffix":
			req.Header.Set("Authorization", bearer+"-1")
		case "short":
			req.Header.Set("Authorization", "Bearer sk-tooShort")
		case "cookie":
			req.Header.Del("Authorization")
			req.Header.Set("Cookie", "session=hidden")
		default:
			req.Header.Add(header, bearer)
		}
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		if i < 10 {
			require.Equal(t, 401, w.Code, header)
		} else {
			require.Equal(t, 429, w.Code)
			assert.Equal(t, "60", w.Header().Get("Retry-After"))
		}
		assert.NotContains(t, w.Body.String(), "hidden")
		assert.NotContains(t, w.Body.String(), bearer)
	}
	w := httptest.NewRecorder()
	r.control(w, httptest.NewRequest("GET", "/status", nil))
	assert.Equal(t, int64(10), ojson.Get(w.Body.String(), "anti_abuse.access_denied").Int())
	assert.Equal(t, int64(1), ojson.Get(w.Body.String(), "anti_abuse.throttled").Int())
}

func TestHubParallelAdmission(t *testing.T) {
	var a admission
	a.limiter.Init(0)
	engine := gin.New()
	// Simulate the verified identity supplied by TokenAuth. Hold connections
	// until explicitly cancelled, without touching a database or supplier.
	entered := make(chan struct{}, 17)
	engine.Use(a.ingress, func(c *gin.Context) {
		token, _ := strconv.Atoi(c.Param("key"))
		c.Set("id", (token-1)/3+1)
		c.Set("token_id", token)
		c.Set("token_key", fixtureKey("valid"))
		c.Set("token_expired_time", time.Now().Add(time.Hour).Unix())
	}, a.authenticated)
	for _, path := range []string{"/chat/:key", "/responses/:key"} {
		engine.POST(path, func(c *gin.Context) {
			entered <- struct{}{}
			<-c.Request.Context().Done()
			c.Status(204)
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	results := make(chan int, 17)
	start := func(path string, want int) {
		go func() {
			req := httptest.NewRequestWithContext(ctx, "POST", path, nil)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+fixtureKey("valid"))
			w := httptest.NewRecorder()
			engine.ServeHTTP(w, req)
			results <- w.Code
		}()
		select {
		case <-entered:
			require.Equal(t, 204, want, path)
		case status := <-results:
			require.Equal(t, want, status, path)
		}
	}
	for i := range 4 {
		first := strconv.Itoa(i*3 + 1)
		start("/chat/"+first, 204)
		start("/responses/"+first, 204)
		start("/chat/"+first, 429)
		for range 2 {
			start("/chat/"+strconv.Itoa(i*3+2), 204)
		}
		start("/responses/"+strconv.Itoa(i*3+3), 429)
	}
	start("/responses/13", 429)
	cancel()
	for range 16 {
		require.Equal(t, 204, <-results)
	}
	req := httptest.NewRequestWithContext(ctx, "POST", "/chat/1", nil)
	req.Header.Set("Authorization", "Bearer "+fixtureKey("valid"))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	assert.Equal(t, 204, w.Code)
}

func TestHubRateLimits(t *testing.T) {
	var a admission
	a.limiter.Init(0)
	engine := gin.New()
	engine.Use(a.ingress, func(c *gin.Context) {
		c.Set("id", 1)
		c.Set("token_id", 1)
		if c.FullPath() == "/responses" {
			c.Set("token_id", 2)
		}
		c.Set("token_key", fixtureKey("valid"))
		c.Set("token_expired_time", time.Now().Add(time.Hour).Unix())
	}, a.authenticated)
	for _, path := range []string{"/chat", "/responses"} {
		engine.POST(path, func(c *gin.Context) { c.Status(204) })
	}
	for _, tc := range []struct {
		path          string
		count, status int
	}{
		{"/chat", 40, 204}, {"/responses", 19, 204}, {"/chat", 1, 429}, {"/responses", 1, 429},
	} {
		for range tc.count {
			req := httptest.NewRequest("POST", tc.path, nil)
			req.Header.Set("Authorization", "Bearer "+fixtureKey("valid"))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			engine.ServeHTTP(w, req)
			require.Equal(t, tc.status, w.Code)
			if tc.status == 429 {
				assert.Equal(t, "60", w.Header().Get("Retry-After"))
			}
		}
	}
}

func TestStartRequiresPrivateCredentialsAndRUB(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOST", "127.0.0.1")
	t.Setenv("CREDENTIALS_DIRECTORY", dir)
	t.Setenv("BATCH_UPDATE_ENABLED", "false")
	p := filepath.Join(dir, "policy")
	config := samplePolicy()
	config.Name = ""
	b, err := common.Marshal(config)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(p, b, 0600))
	oldPrivacy, oldRedis, oldRegister, oldRate := common.HubRelayPrivacy, common.RedisEnabled, common.RegisterEnabled, common.QuotaPerUnit
	settings := operation_setting.GetGeneralSetting()
	original := *settings
	oldDB := model.DB
	t.Cleanup(func() {
		common.HubRelayPrivacy, common.RedisEnabled, common.RegisterEnabled, common.QuotaPerUnit = oldPrivacy, oldRedis, oldRegister, oldRate
		*settings = original
		model.DB = oldDB
	})
	common.HubRelayPrivacy, common.RedisEnabled, common.RegisterEnabled = true, false, false
	settings.QuotaDisplayType = "CUSTOM"
	settings.CustomCurrencySymbol = "₽"
	settings.CustomCurrencyExchangeRate = 1
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	common.QuotaPerUnit = 500000
	_, err = Start(ctx, p)
	require.ErrorContains(t, err, "exclusive")
	common.QuotaPerUnit = units
	_, err = Start(ctx, p)
	require.ErrorContains(t, err, "credential")
	file := filepath.Join(dir, "plusvibe")
	require.NoError(t, os.WriteFile(file, []byte("synthetic-test-only"), 0600))
	require.NoError(t, os.Chmod(file, 0644))
	_, err = Start(ctx, p)
	require.ErrorContains(t, err, "credential")
	require.NoError(t, os.Chmod(file, 0400))
	db, err := gorm.Open(sqlite.Open(":memory:"))
	require.NoError(t, err)
	model.DB = db
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	r, err := Start(ctx, p)
	require.NoError(t, err)
	assert.False(t, r.active(r.current.Load()))
	assert.True(t, r.monitor)
	t.Setenv("HUB_PLUSVIBE_MODE", "live")
	t.Setenv("HUB_PLUSVIBE_CONTROL_DIR", "")
	_, err = Start(ctx, p)
	require.ErrorContains(t, err, "control")
	t.Setenv("HUB_PLUSVIBE_CONTROL_DIR", dir)
	require.NoError(t, os.Chmod(p, 0644))
	_, err = Start(ctx, p)
	require.ErrorContains(t, err, "policy")
	require.NoError(t, os.Chmod(p, 0600))
	config.GlobalDaily = 0
	noLimit, err := common.Marshal(config)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(p, noLimit, 0600))
	_, err = Start(ctx, p)
	require.ErrorContains(t, err, "global_daily_rub")
	config.GlobalDaily, config.RoutePending = 20, 0
	noLimit, err = common.Marshal(config)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(p, noLimit, 0600))
	_, err = Start(ctx, p)
	require.ErrorContains(t, err, "route_pending_rub")
	require.NoError(t, os.WriteFile(p, b, 0600))
	require.NoError(t, os.Chmod(dir, 0755))
	_, err = Start(ctx, p)
	require.ErrorContains(t, err, "private control")
	require.NoError(t, os.Chmod(dir, 0700))
	r, err = Start(ctx, p)
	require.NoError(t, err)
	assert.NotNil(t, r.pause.Load())
}

func TestPublicModelInResponses(t *testing.T) {
	for _, tc := range []struct {
		body              string
		stream, responses bool
	}{
		{`{"model":"` + pin + `","choices":[{"message":{"content":"` + pin + `"}}],"usage":` + chatUsage + `}`, false, false},
		{strings.Replace(chatStream, `"choices"`, `"model":"`+pin+`","choices"`, 1), true, false},
		{"data: {\"type\":\"response.completed\",\"response\":" + strings.Replace(responseBody, `"status"`, `"model":"`+pin+`","status"`, 1) + "}\n\n", true, true},
	} {
		res := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(tc.body))}
		if tc.stream {
			res.Header.Set("Content-Type", "text/event-stream")
		}
		w := httptest.NewRecorder()
		_, final, err := readResult(res, w, tc.stream, tc.responses, 128, "synthetic-supplier-key", lanes[Model])
		require.NoError(t, err)
		data := w.Body.String() + string(final)
		assert.Contains(t, data, `"model":"`+Model+`"`)
		assert.NotContains(t, data, `"model":"`+pin+`"`)
		if !tc.stream {
			assert.Contains(t, data, `"content":"`+pin+`"`)
		}
	}
}

func TestMonitorRoutes(t *testing.T) {
	config := samplePolicy()
	config.Name = ""
	config.PerCall = 8
	config.Offers = []offer{{Model, config.Retail}, {flash1017, config.Retail}, {pro0813, config.Retail}}
	config.Retail = rates{}
	r := &Relay{monitor: true, path: filepath.Join(t.TempDir(), "policy")}
	raw, err := common.Marshal(config)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(r.path, raw, 0600))
	pro := strings.ReplaceAll(variant, Model, "deepseek/"+pro0813)
	data := strings.TrimSuffix(pricing, "]}") + `,{"model":"` + flash1017 + `","variants":[` + strings.ReplaceAll(variant, Model, flash1017) + `]},{"model":"` + pro0813 + `","variants":[` + pro + `]}]}`
	r.client = &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		assert.Equal(t, "GET", req.Method)
		assert.Empty(t, req.Header.Get("Authorization"))
		assert.Equal(t, "/v1/pricing", req.URL.Path)
		return &http.Response{StatusCode: 200, Header: http.Header{"Date": {time.Now().UTC().Format(http.TimeFormat)}}, Body: io.NopCloser(strings.NewReader(data))}, nil
	})}
	require.NoError(t, r.refresh(t.Context()))
	b := r.current.Load()
	require.Len(t, b.Quotes, 3)
	assert.Equal(t, "deepseek/"+pro0813+":garnet", b.Quotes[pro0813].Route)
	data = strings.Replace(data, "deepseek/"+pro0813+":garnet", pro0813+":garnet", 1)
	require.NoError(t, r.refresh(t.Context()))
	assert.NotContains(t, r.current.Load().Quotes, pro0813)
	r.monitor = false
	require.NoError(t, r.refresh(t.Context()))
	assert.Len(t, r.current.Load().Quotes, 1)
	config.RoutePending = 0
	raw, err = common.Marshal(config)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(r.path, raw, 0600))
	require.Error(t, r.refresh(t.Context()))
	assert.Nil(t, r.current.Load())
	config.RoutePending, config.GlobalDaily = 12, 0
	raw, err = common.Marshal(config)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(r.path, raw, 0600))
	require.Error(t, r.refresh(t.Context()))
	assert.Nil(t, r.current.Load())
	u, err := measure(ojson.Parse(`{"prompt_tokens":1000000,"completion_tokens":1,"total_tokens":1000001}`), false, 128, 1048576)
	require.NoError(t, err)
	assert.Equal(t, 1000000, u.Input)
}
