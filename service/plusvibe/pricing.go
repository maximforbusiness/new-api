// Package plusvibe implements the opt-in API Hub text-only RUB relay.
package plusvibe

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MoeForge/moego/ojson"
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
	units        = model.HubUnitsPerRUB
	contextLimit = 600_000
	flash1017    = "deepseek-v4.1-flash-1017"
	pro0813      = "deepseek-v4-pro-0813"
	brokerSocket = "/run/bbsecrets-hub.sock"
)

// These are reviewed supplier identifiers, not prices or permission to sell.
type lane struct {
	Name, API string
	Context   int
}

var lanes = map[string]lane{
	Model:     {Model, Model, contextLimit},
	flash1017: {flash1017, flash1017, contextLimit},
	pro0813:   {pro0813, "deepseek/" + pro0813, 1_048_576},
}

func (l lane) pin() string { return l.API + ":garnet" }

type rates struct {
	Input  int `json:"input"`
	Output int `json:"output"`
	Read   int `json:"cache_read"`
	Write  int `json:"cache_write"`
}

type customer struct {
	UserID  int        `json:"user_id"`
	TokenID int        `json:"token_id"`
	Budget  *keyBudget `json:"budget,omitempty"`
}

type keyBudget struct {
	Hour    *int `json:"hour_rub,omitempty"`
	Day     *int `json:"day_rub,omitempty"`
	Month   *int `json:"month_rub,omitempty"`
	Session *struct {
		RUB   int   `json:"rub"`
		Start int64 `json:"start_unix"`
		End   int64 `json:"end_unix"`
	} `json:"session,omitempty"`
}

func (b keyBudget) limits() (model.HubKeyLimits, error) {
	var limits model.HubKeyLimits
	for _, period := range []struct {
		rub   *int
		value *int
	}{
		{b.Hour, &limits.Hour}, {b.Day, &limits.Day}, {b.Month, &limits.Month},
	} {
		if period.rub == nil {
			continue
		}
		if *period.rub < 1 || *period.rub > 1_000_000 {
			return limits, badPrice
		}
		*period.value = *period.rub * units
	}
	if session := b.Session; session != nil {
		if session.RUB < 1 || session.RUB > 1_000_000 || session.Start <= 0 || session.End <= session.Start || session.End > 253402300799 {
			return limits, badPrice
		}
		limits.Session, limits.Start, limits.End = session.RUB*units, session.Start, session.End
	}
	if limits == (model.HubKeyLimits{}) {
		return limits, badPrice
	}
	return limits, nil
}

type offer struct {
	Name   string `json:"model"`
	Retail rates  `json:"kopecks_per_million"`
}

type policy struct {
	Version      string     `json:"version"`
	Retail       rates      `json:"kopecks_per_million"`
	Margin       int        `json:"min_margin_bps"`
	Overhead     *int       `json:"purchase_overhead_bps"`
	Daily        int        `json:"daily_rub"`
	GlobalDaily  int        `json:"global_daily_rub,omitempty"`
	RoutePending int        `json:"route_pending_rub,omitempty"`
	PerCall      int        `json:"per_call_rub"`
	MaxOutput    uint       `json:"max_output"`
	UserID       int        `json:"user_id"`
	TokenID      int        `json:"token_id"`
	Customers    []customer `json:"customers,omitempty"`
	Offers       []offer    `json:"offers,omitempty"`
	Name         string     `json:"model,omitempty"`
}

type quote struct {
	Policy  policy
	Buy     rates
	Checked time.Time
	Route   string
	Stream  bool
}

type priceBook struct {
	Checked  time.Time
	Policies map[string]policy
	Quotes   map[string]*quote
	Buyers   map[int]int
	budgets  map[int]model.HubKeyLimits
}

// A different identity for each operator pause; a pending resume must not
// override a later emergency stop while it waits for pricing.
type pauseMarker struct{ _ byte }

type Relay struct {
	guard     admission
	path      string
	monitor   bool
	pause     atomic.Pointer[pauseMarker]
	refreshMu sync.Mutex
	key       string
	client    *http.Client
	current   atomic.Pointer[priceBook]
}

var versionLabel = regexp.MustCompile(`^[A-Za-z0-9._-]{1,65}$`)
var badPrice = errors.New("unavailable or unsafe PlusVibe price")

func (p policy) valid() bool {
	return versionLabel.MatchString(p.Version) &&
		lanes[p.Name].Context > 0 &&
		p.Margin > 0 && p.Margin < 10000 &&
		p.Overhead != nil && *p.Overhead >= 0 && *p.Overhead <= 10000 &&
		p.Daily >= p.PerCall && p.Daily <= 1000000 &&
		p.PerCall > 0 && p.PerCall <= common.MaxQuota/units &&
		p.MaxOutput > 0 && p.MaxOutput <= 393216 &&
		min(p.Retail.Input, p.Retail.Output, p.Retail.Read, p.Retail.Write) > 0 &&
		max(p.Retail.Input, p.Retail.Output, p.Retail.Read, p.Retail.Write) <= common.MaxQuota
}

// A misspelled, null or duplicated optional limit must not silently remove
// spending protection. Only inspect the local policy, never customer input.
func policyFields(obj ojson.Result, allowed ...string) bool {
	if !obj.IsObject() {
		return false
	}
	seen := make(map[string]bool)
	for key, value := range obj.All() {
		if seen[key.Str] || value.Type == ojson.Null || !slices.Contains(allowed, key.Str) {
			return false
		}
		seen[key.Str] = true
	}
	return true
}

func validBudgetFields(raw []byte) bool {
	root := ojson.ParseBytes(raw)
	if !policyFields(root, "version", "kopecks_per_million", "min_margin_bps", "purchase_overhead_bps", "daily_rub", "global_daily_rub", "route_pending_rub", "per_call_rub", "max_output", "user_id", "token_id", "customers", "offers", "model") {
		return false
	}
	for buyer := range root.Get("customers").Values() {
		if !policyFields(buyer, "user_id", "token_id", "budget") {
			return false
		}
		budget := buyer.Get("budget")
		if !budget.Exists() {
			continue
		}
		if !policyFields(budget, "hour_rub", "day_rub", "month_rub", "session") {
			return false
		}
		if session := budget.Get("session"); session.Exists() && !policyFields(session, "rub", "start_unix", "end_unix") {
			return false
		}
	}
	return true
}

// A single daily cap is shared across this user's keys and models. The
// accepted snapshot contains only the caller, never the other customers.
func loadPolicy(path string) (*priceBook, error) {
	var p policy
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 1<<20 {
		return nil, badPrice
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) > 1<<20 || common.Unmarshal(raw, &p) != nil || !validBudgetFields(raw) {
		return nil, badPrice
	}
	customers, offers := p.Customers, p.Offers
	if len(customers) == 0 {
		customers = []customer{{UserID: p.UserID, TokenID: p.TokenID}}
	} else if p.UserID != 0 || p.TokenID != 0 {
		return nil, badPrice
	}
	if len(offers) == 0 {
		offers = []offer{{Model, p.Retail}}
	} else if p.Retail != (rates{}) {
		return nil, badPrice
	}
	if p.Name != "" || len(p.Version) > 48 || p.GlobalDaily < 0 || p.GlobalDaily > 1_000_000 || p.GlobalDaily != 0 && p.GlobalDaily < p.PerCall {
		return nil, badPrice
	}
	if p.RoutePending < 0 || p.RoutePending > 1_000_000 || p.RoutePending != 0 && p.RoutePending < p.PerCall {
		return nil, badPrice
	}
	b := &priceBook{budgets: make(map[int]model.HubKeyLimits), Policies: make(map[string]policy), Quotes: make(map[string]*quote), Buyers: make(map[int]int)}
	for _, buyer := range customers {
		if buyer.UserID <= 0 || buyer.TokenID <= 0 || b.Buyers[buyer.TokenID] != 0 {
			return nil, badPrice
		}
		if buyer.Budget != nil {
			limits, err := buyer.Budget.limits()
			if err != nil {
				return nil, err
			}
			b.budgets[buyer.TokenID] = limits
		}
		b.Buyers[buyer.TokenID] = buyer.UserID
	}
	p.UserID, p.TokenID = 0, 0
	p.Customers = nil
	p.Offers = nil
	version := p.Version
	for _, item := range offers {
		p.Version = version
		p.Name, p.Retail = item.Name, item.Retail

		if !p.valid() || p.Name == flash1017 && p.MaxOutput > 131072 || b.Policies[p.Name].Name != "" {
			return nil, badPrice
		}

		// Tie a client price lock to the actual terms even if the operator
		// accidentally reuses a human-readable version label.
		termsPolicy := p
		termsPolicy.RoutePending = 0 // internal risk settings are not customer prices
		terms, err := common.Marshal(termsPolicy)
		if err != nil {
			return nil, badPrice
		}
		digest := sha256.Sum256(terms)
		p.Version += fmt.Sprintf("-%x", digest[:8])
		b.Policies[p.Name] = p
	}
	return b, nil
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
	initial, err := loadPolicy(path)
	if err != nil {
		return nil, errors.New("invalid PlusVibe policy")
	}
	transport := &http.Transport{ResponseHeaderTimeout: 45 * time.Second, IdleConnTimeout: 70 * time.Second}
	r := &Relay{path: path, monitor: os.Getenv("HUB_PLUSVIBE_MODE") != "live"}
	if os.Getenv("HUB_PLUSVIBE_TRANSPORT") == "broker" {
		transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", brokerSocket)
		}
	} else {
		if os.Getenv("HUB_PLUSVIBE_TRANSPORT") != "" {
			return nil, errors.New("invalid PlusVibe transport")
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
		r.key = key
	}
	if !r.monitor && os.Getenv("HUB_PLUSVIBE_CONTROL_DIR") == "" {
		return nil, errors.New("live mode requires local control")
	}
	if !r.monitor && (initial.Policies[Model].GlobalDaily == 0 || initial.Policies[Model].RoutePending == 0) {
		return nil, errors.New("live mode requires global_daily_rub, route_pending_rub and a piloted route")
	}
	if err := model.DB.AutoMigrate(&model.HubCharge{}); err != nil {
		return nil, err
	}
	r.client = &http.Client{Transport: transport, Timeout: 100 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	// Require a local resume after each live start, including restarts after a pause.
	if !r.monitor {
		r.pause.Store(&pauseMarker{})
	}
	if err := r.startControl(ctx); err != nil {
		return nil, err
	}
	if !r.monitor {
		go r.reconcileLoop(ctx)
	}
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
	target := base
	if r.key == "" {
		target = "http://broker.invalid/v1"
	}
	req, err := http.NewRequestWithContext(ctx, method, target+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if r.key != "" {
		req.Header.Set("Authorization", "Bearer "+r.key)
	}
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
	r.refreshMu.Lock()
	defer r.refreshMu.Unlock()
	defer func() {
		if err != nil {
			r.current.Store(nil)
		}
	}()
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	book, err := loadPolicy(r.path)
	if err != nil {
		return err
	}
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
	book.Checked = checked
	for name, p := range book.Policies {
		// Only 1214 has been piloted. Additional routes are preview-only
		// until individually verified and explicitly admitted in code.
		if !r.monitor && (name != Model || p.GlobalDaily == 0 || p.RoutePending == 0) {
			continue
		}
		buy, err := p.purchase(body)
		if err != nil || r.key == "" && max(buy.Input, buy.Output) > 10000 {
			continue
		}
		book.Quotes[name] = &quote{Policy: p, Buy: buy, Checked: checked, Route: lanes[name].pin()}
	}
	if len(book.Quotes) == 0 {
		return badPrice
	}
	r.current.Store(book)
	return nil
}

func (p policy) purchase(data []byte) (rates, error) {
	l := lanes[p.Name]
	if l.Context == 0 {
		return rates{}, badPrice
	}
	pin := l.pin()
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
		if row.Model != l.Name {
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
				common.Unmarshal(v["addressAs"], &address) != nil || address != pin && address != l.API ||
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

func (r *Relay) active(b *priceBook) bool {
	return b != nil && r.pause.Load() == nil && b == r.current.Load() && time.Since(b.Checked) >= 0 && time.Since(b.Checked) < 90*time.Second
}
