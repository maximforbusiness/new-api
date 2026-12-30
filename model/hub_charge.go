package model

import (
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const HubUnitsPerRUB = 100_000_000

// Longer than the supplier generation and history deadlines combined.
const HubReviewAge = 3 * time.Minute

// HubCharge is the primary ledger. Unlike consume logs it cannot be disabled,
// pruned with telemetry, or written to a second DB outside the wallet transaction.
// Never put a request, credential, provider response or client-supplied text here.
type HubCharge struct {
	ID            string `gorm:"primaryKey;size:64"`
	UserID        int    `gorm:"index:idx_hub_budget,priority:1"`
	TokenID       int
	CreatedAt     int64  `gorm:"index:idx_hub_budget,priority:2"`
	State         string `gorm:"size:16"`
	Reserved      int
	Charge        int
	Quote         string `gorm:"type:text"`
	Usage         string `gorm:"type:text"`
	ConfirmedCost int
	ProviderID    *string `gorm:"size:36;uniqueIndex"`
}

var (
	// SQLite has no row locks. Serialize admissions on its exclusive gateway.
	hubSQLiteAdmission sync.Mutex
	ErrHubRouteBusy    = errors.New("hub route concurrency reduced")
	ErrHubRouteRisk    = errors.New("hub route pending limit or quarantine")
	ErrHubKeyLimit     = errors.New("hub key budget reached")
	ErrHubExposure     = errors.New("hub exposure limit reached")
	ErrHubBudget       = errors.New("insufficient hub budget")
	ErrHubDuplicate    = errors.New("hub operation already exists")
)

// Lock in the same order on admission and settlement. Holds reduce available
// funds without ever exposing a transient zero balance to TokenAuth (which
// permanently disables exhausted keys). Only for the exclusive wallet relay.
func hubWallet(tx *gorm.DB, userID, tokenID int) (User, Token, error) {
	var user User
	var token Token
	err := lockForUpdate(tx).Unscoped().Select("id", "quota", "used_quota", "status", "deleted_at").First(&user, userID).Error
	if err == nil {
		err = lockForUpdate(tx).Unscoped().Select("id", "remain_quota", "used_quota", "status", "expired_time", "unlimited_quota", "deleted_at").Where("user_id = ?", userID).First(&token, tokenID).Error
	}
	return user, token, err
}

// HubKeyLimits are optional additional ceilings, in ledger units. A configured
// session is a fixed validity window, not a budget reset by the first request.
type HubKeyLimits struct {
	Hour, Day, Month, Session int
	Start, End                int64
}

type HubRouteRisk struct {
	Pending      int64 `json:"pending_units"`
	Holds        int   `json:"holds"`
	Disputes     int   `json:"disputes"`
	Overdue      int   `json:"overdue"`
	OverdueUnits int64 `json:"overdue_units"`
}

// Old holds no longer occupy a live generation slot, but their financial
// exposure remains in Pending. Zero means stop, -1 means no extra restriction.
func (risk HubRouteRisk) ParallelLimit(ceiling int) int {
	if risk.Disputes != 0 || risk.Pending >= int64(ceiling) {
		return 0
	}
	switch {
	case risk.OverdueUnits*4 >= int64(ceiling)*3:
		return 1
	case risk.OverdueUnits*2 >= int64(ceiling):
		return 4
	case risk.OverdueUnits > 0:
		return 8
	default:
		return -1
	}
}

// Read the immutable route from the stored snapshot, including pre-limit holds.
// Do not group by tariff version, buyer or admission day. Only the open set is
// decoded, without database-specific JSON operators or a second source of truth.
func HubRouteRisks(db *gorm.DB) (map[string]HubRouteRisk, error) {
	var open []HubCharge
	if err := db.Select("quote", "reserved", "state", "created_at").Where("state IN ('held','disputed')").Find(&open).Error; err != nil {
		return nil, err
	}
	risks := make(map[string]HubRouteRisk)
	cutoff := time.Now().Add(-HubReviewAge).Unix()
	for _, h := range open {
		var snapshot struct{ Route string }
		if common.UnmarshalJsonStr(h.Quote, &snapshot) != nil || snapshot.Route == "" || h.Reserved <= 0 || h.Reserved > common.MaxQuota {
			return nil, ErrHubExposure
		}
		risk := risks[snapshot.Route]
		if risk.Pending > int64(common.MaxWalletQuota-h.Reserved) {
			return nil, ErrHubExposure
		}
		risk.Pending += int64(h.Reserved)
		risk.Holds++
		if h.State == "disputed" {
			risk.Disputes++
		} else if h.CreatedAt <= cutoff {
			risk.Overdue++
			risk.OverdueUnits += int64(h.Reserved)
		}
		risks[snapshot.Route] = risk
	}
	return risks, nil
}

func (limits HubKeyLimits) check(tx *gorm.DB, h HubCharge, now time.Time) error {
	if limits == (HubKeyLimits{}) {
		return nil
	}
	if limits.Session != 0 && (limits.Start <= 0 || now.Unix() < limits.Start || now.Unix() >= limits.End) {
		return ErrHubKeyLimit
	}
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	hour := day.Add(time.Duration(now.Hour()) * time.Hour).Unix()
	month := day.AddDate(0, 0, 1-day.Day()).Unix()
	from := month
	if limits.Session != 0 {
		from = min(from, limits.Start)
	}
	// Aggregate the four windows in one scan under the wallet lock.
	var spent struct{ HourSpent, DaySpent, MonthSpent, SessionSpent int64 }
	const amount = `CASE WHEN state IN ('held','disputed') THEN reserved ELSE charge END`
	err := tx.Model(&HubCharge{}).Select(`COALESCE(SUM(CASE WHEN created_at >= ? THEN `+amount+` ELSE 0 END),0) AS hour_spent,
 COALESCE(SUM(CASE WHEN created_at >= ? THEN `+amount+` ELSE 0 END),0) AS day_spent,
 COALESCE(SUM(CASE WHEN created_at >= ? THEN `+amount+` ELSE 0 END),0) AS month_spent,
 COALESCE(SUM(CASE WHEN created_at >= ? THEN `+amount+` ELSE 0 END),0) AS session_spent`, hour, day.Unix(), month, limits.Start).
		Where("user_id = ? AND token_id = ? AND created_at >= ?", h.UserID, h.TokenID, from).Scan(&spent).Error
	if err != nil {
		return err
	}
	for _, period := range []struct {
		limit int
		used  int64
	}{
		{limits.Hour, spent.HourSpent}, {limits.Day, spent.DaySpent},
		{limits.Month, spent.MonthSpent}, {limits.Session, spent.SessionSpent},
	} {
		if period.limit == 0 {
			continue
		}
		if period.limit < h.Reserved || period.limit > common.MaxWalletQuota || period.used < 0 || period.used > int64(period.limit-h.Reserved) {
			return ErrHubKeyLimit
		}
	}
	return nil
}

func ReserveHubCharge(h HubCharge, dailyLimit, globalLimit, routeLimit int, keyLimits HubKeyLimits) error {
	var snapshot struct{ Route string }
	if routeLimit <= 0 || routeLimit > common.MaxWalletQuota || common.UnmarshalJsonStr(h.Quote, &snapshot) != nil || snapshot.Route == "" {
		return ErrHubRouteRisk
	}
	if globalLimit <= 0 || globalLimit > common.MaxWalletQuota {
		return ErrHubExposure
	}
	if h.ID == "" || h.UserID <= 0 || h.TokenID <= 0 || h.Reserved <= 0 || h.Reserved > common.MaxQuota || dailyLimit <= 0 || dailyLimit > common.MaxWalletQuota || h.Charge != 0 {
		return ErrHubBudget
	}
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		hubSQLiteAdmission.Lock()
		defer hubSQLiteAdmission.Unlock()
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		// Serialize across different wallets before taking any balance snapshot.
		// The currency option must exist on a dedicated RUB gateway. Settlement
		// and waiver can only reduce or preserve exposure, never increase it.
		var scale Option
		if err := lockForUpdate(tx).Where(&Option{Key: "QuotaPerUnit"}).Take(&scale).Error; err != nil {
			return err
		}
		if value, err := strconv.ParseFloat(scale.Value, 64); err != nil || value != HubUnitsPerRUB {
			return ErrHubExposure
		}
		user, token, err := hubWallet(tx, h.UserID, h.TokenID)
		if err != nil {
			return err
		}
		now := time.Now().In(time.FixedZone("MSK", 10800))
		if user.Status != common.UserStatusEnabled || user.DeletedAt.Valid || token.DeletedAt.Valid || token.Status != common.TokenStatusEnabled || token.UnlimitedQuota || token.ExpiredTime <= now.Unix() {
			return ErrHubBudget
		}
		var duplicate int64
		if err = tx.Model(&HubCharge{}).Where("id = ?", h.ID).Count(&duplicate).Error; err != nil {
			return err
		}
		if duplicate != 0 {
			return ErrHubDuplicate
		}
		day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).Unix()
		var totals struct{ Wallet, KeyHeld, Spent int64 }
		// Pending requests from yesterday still encumber the wallet, but belong
		// to the budget day on which their price was accepted.
		err = tx.Model(&HubCharge{}).Select(`COALESCE(SUM(CASE WHEN state IN ('held','disputed') THEN reserved ELSE 0 END),0) AS wallet,
 COALESCE(SUM(CASE WHEN state IN ('held','disputed') AND token_id = ? THEN reserved ELSE 0 END),0) AS key_held,
 COALESCE(SUM(CASE WHEN created_at >= ? THEN CASE WHEN state IN ('held','disputed') THEN reserved ELSE charge END ELSE 0 END),0) AS spent`, h.TokenID, day).Where("user_id = ? AND (created_at >= ? OR state IN ('held','disputed'))", h.UserID, day).Scan(&totals).Error
		if err != nil {
			return err
		}
		if user.Quota < h.Reserved || token.RemainQuota < h.Reserved || int64(user.Quota-h.Reserved) < totals.Wallet || int64(token.RemainQuota-h.Reserved) < totals.KeyHeld || int64(dailyLimit-h.Reserved) < totals.Spent {
			return ErrHubBudget
		}
		// Conservative exposure, not the supplier invoice. Include unresolved
		// holds across midnight and count waived work at the original reserve
		// for its admission day. Releasing a known rejection costs nothing.
		var exposure int64
		err = tx.Model(&HubCharge{}).Select(`COALESCE(SUM(CASE WHEN state IN ('held','disputed','waived') THEN reserved ELSE charge END),0)`).Where("created_at >= ? OR state IN ('held','disputed')", day).Scan(&exposure).Error
		if err != nil {
			return err
		}
		if exposure < 0 || exposure > int64(globalLimit-h.Reserved) {
			return ErrHubExposure
		}
		if err := keyLimits.check(tx, h, now); err != nil {
			return err
		}
		risks, err := HubRouteRisks(tx)
		if err != nil {
			return err
		}
		risk := risks[snapshot.Route]
		if risk.Disputes > 0 || risk.Pending > int64(routeLimit-h.Reserved) {
			return ErrHubRouteRisk
		}
		if cap := risk.ParallelLimit(routeLimit); cap > 0 && risk.Holds-risk.Overdue >= cap {
			return ErrHubRouteBusy
		}
		h.State = "held"
		h.CreatedAt = now.Unix()
		return tx.Create(&h).Error
	})
}

// Bind the provider ID before consuming the stream so a restart still leaves
// a reconciliation handle. A supplier record may back at most one debit.
func BindHubPurchase(id, providerID string) error {
	if providerID == "" {
		return ErrHubBudget
	}
	result := DB.Model(&HubCharge{}).Where("id = ? AND state = ? AND provider_id IS NULL", id, "held").Update("provider_id", providerID)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrHubDuplicate
	}
	return nil
}

// A zero settlement releases the entire hold. An unknown outcome stays held
// for reconciliation, never silently re-sent or billed at the upper bound.
func SettleHubCharge(id string, charge, confirmedCost int, usage string) error {
	return settleHubCharge(id, charge, confirmedCost, usage, "held")
}

// A background check must never close a disputed operation. Only an explicit
// operator recheck with matching history may complete it, never a zero release.
func ResolveHubDispute(id string, charge, confirmedCost int, usage string) error {
	if charge <= 0 {
		return ErrHubBudget
	}
	return settleHubCharge(id, charge, confirmedCost, usage, "disputed")
}

func DisputeHubCharge(id string) error {
	// Order quarantine against admission even on MySQL REPEATABLE READ.
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		hubSQLiteAdmission.Lock()
		defer hubSQLiteAdmission.Unlock()
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var scale Option
		if err := lockForUpdate(tx).Where(&Option{Key: "QuotaPerUnit"}).Take(&scale).Error; err != nil {
			return err
		}
		result := tx.Model(&HubCharge{}).Where("id = ? AND state = ?", id, "held").Update("state", "disputed")
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 1 {
			return nil
		}
		var existing HubCharge
		if err := tx.Select("state").Where("id = ?", id).Take(&existing).Error; err != nil {
			return err
		}
		if existing.State == "disputed" {
			return nil
		}
		return ErrHubDuplicate
	})
}

func settleHubCharge(id string, charge, confirmedCost int, usage, expectedState string) error {
	if charge < 0 || confirmedCost < 0 || confirmedCost > charge {
		return ErrHubBudget
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var h HubCharge
		if err := tx.Where("id = ?", id).First(&h).Error; err != nil {
			return err
		}
		if h.State != expectedState || charge > h.Reserved || charge > 0 && (h.ProviderID == nil || confirmedCost == 0 || usage == "" || h.Usage != usage) {
			return ErrHubBudget
		}
		user, token, err := hubWallet(tx, h.UserID, h.TokenID)
		if err != nil {
			return err
		}
		state := "released"
		if charge > 0 {
			state = "settled"
			if user.Quota < charge || token.RemainQuota < charge || user.UsedQuota > common.MaxWalletQuota-charge || token.UsedQuota > common.MaxWalletQuota-charge {
				return ErrHubBudget
			}
			if err = tx.Unscoped().Model(&user).Updates(map[string]any{"quota": user.Quota - charge, "used_quota": user.UsedQuota + charge, "request_count": gorm.Expr("request_count + 1")}).Error; err != nil {
				return err
			}
			if err = tx.Unscoped().Model(&token).Updates(map[string]any{"remain_quota": token.RemainQuota - charge, "used_quota": token.UsedQuota + charge, "accessed_time": time.Now().Unix()}).Error; err != nil {
				return err
			}
		}
		result := tx.Model(&h).Where("state = ?", expectedState).Updates(map[string]any{"state": state, "charge": charge, "usage": usage, "confirmed_cost": confirmedCost})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrHubDuplicate
		}
		return nil
	})
}

// StageHubUsage persists only validated counters, before the history lookup.
// Incomplete streams and attempts without a provider UUID are never staged.
func StageHubUsage(id, providerID, usage string) error {
	if providerID == "" || usage == "" {
		return ErrHubBudget
	}
	result := DB.Model(&HubCharge{}).Where("id = ? AND provider_id = ? AND state = ?", id, providerID, "held").Where(map[string]any{"usage": ""}).Update("usage", usage)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrHubDuplicate
	}
	return nil
}

func HubReceipt(userID, tokenID int, id string) (HubCharge, error) {
	var h HubCharge
	err := DB.Where("user_id = ? AND token_id = ? AND id = ?", userID, tokenID, id).Take(&h).Error
	return h, err
}

// Keyset pagination also lets the reconciler advance past disputed entries.
func PendingHubCharges(after string, before int64, stagedOnly bool) ([]HubCharge, error) {
	var rows []HubCharge
	query := DB.Where("state IN ('held','disputed') AND created_at <= ? AND id > ?", before, after)
	if stagedOnly {
		query = query.Where("state = ? AND provider_id IS NOT NULL", "held").Not(map[string]any{"usage": ""})
	}
	err := query.Order("id").Limit(25).Find(&rows).Error
	return rows, err
}

// Waivers do not mutate wallet balances. The conditional update competes
// with settlement's final CAS: a losing debit rolls back in its entirety.
func WaiveHubCharge(id string) error {
	result := DB.Model(&HubCharge{}).Where("id = ? AND state IN ('held','disputed')", id).Update("state", "waived")
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrHubDuplicate
	}
	return nil
}
