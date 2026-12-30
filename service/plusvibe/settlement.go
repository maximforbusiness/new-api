package plusvibe

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

// Keep the full reserve encumbered. A dispute is durable across tariff reloads
// and restarts, and cannot be cleared by the background worker.
func (r *Relay) dispute(id string) {
	if err := model.DisputeHubCharge(id); err != nil {
		r.pause.Store(&pauseMarker{})
		common.SysError(common.LogText("Hub unable to quarantine operation=%s; paused", id))
		return
	}
	common.SysError(common.LogText("Hub supplier mismatch: operation=%s; route quarantined", id))
}

// Only the ledger transaction winner emits the secondary log. The worker
// never receives a request body, client context or an API credential.
func (r *Relay) finish(ctx context.Context, c *gin.Context, id, rid string, q quote, u usage, encoded string, disputed bool) bool {
	p := q.Policy
	l := lanes[p.Name]
	if !p.valid() || p.UserID <= 0 || p.TokenID <= 0 || q.Route != l.pin() || providerID(rid) == "" {
		return false
	}
	if min(u.Input, u.Output, u.Read, u.Write) < 0 || max(u.Input, u.Output, u.Read, u.Write) > l.Context || u.Output > int(p.MaxOutput) {
		return false
	}
	input := u.Input + u.Read + u.Write
	if input == 0 || input+u.Output > l.Context || min(q.Buy.Input, q.Buy.Output, q.Buy.Read, q.Buy.Write) <= 0 || max(q.Buy.Input, q.Buy.Output, q.Buy.Read, q.Buy.Write) > common.MaxQuota {
		return false
	}
	charge, err := common.QuotaFromDecimalStrict(u.amount(p.Retail))
	if err != nil || charge <= 0 {
		return false
	}
	cost, err := common.QuotaFromDecimalStrict(u.amount(q.Buy))
	if err != nil || cost <= 0 || cost > charge {
		return false
	}
	switch r.checkHistory(ctx, rid, u, cost, l) {
	case historyMatched:
		if disputed {
			err = model.ResolveHubDispute(id, charge, cost, encoded)
		} else {
			err = model.SettleHubCharge(id, charge, cost, encoded)
		}
	case historyConflict:
		if !disputed {
			r.dispute(id)
		}
		return false
	default:
		return false
	}
	if err != nil {
		return false
	}
	other := model.NewLogOther()

	other.SetPublic("tariff", p.Version)
	other.SetPublic("cache_tokens", u.Read)
	other.SetPublic("cache_write_tokens", u.Write)
	other.SetPublic("operation", id)
	other.SetPublic("kopecks_per_million", p.Retail)
	other.SetAdmin("confirmed_cost_quota", cost)
	if c == nil {
		other.SetAdmin("reconciled", true)
		other.SetPublic("usage", u)
		model.RecordTaskBillingLog(model.RecordTaskBillingLogParams{UserId: p.UserID, TokenId: p.TokenID, Group: "default", ModelName: p.Name, Quota: charge, LogType: model.LogTypeConsume, Other: other})
		return true
	}
	model.RecordConsumeLog(c, p.UserID, model.RecordConsumeLogParams{TokenId: p.TokenID, Group: "default", ModelName: p.Name, PromptTokens: u.Input + u.Read + u.Write, CompletionTokens: u.Output, Quota: charge, IsStream: q.Stream, Other: other})
	return true
}

const reviewAge = model.HubReviewAge

func (r *Relay) reconcile(ctx context.Context, h model.HubCharge) bool {
	var q quote
	var u usage
	if r.monitor || h.State != "held" && h.State != "disputed" || h.ProviderID == nil || common.UnmarshalJsonStr(h.Quote, &q) != nil || common.UnmarshalJsonStr(h.Usage, &u) != nil || q.Policy.UserID != h.UserID || q.Policy.TokenID != h.TokenID {
		return false
	}
	return r.finish(ctx, nil, h.ID, *h.ProviderID, q, u, h.Usage, h.State == "disputed")
}

func (r *Relay) reconcileLoop(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	after := ""
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		rows, err := model.PendingHubCharges(after, time.Now().Add(-reviewAge).Unix(), true)
		if err != nil {
			common.SysError(common.LogText("PlusVibe pending ledger unavailable"))
			continue
		}
		after = ""
		for _, h := range rows {
			if ctx.Err() != nil {
				return
			}
			after = h.ID
			r.reconcile(ctx, h)
		}
	}
}
