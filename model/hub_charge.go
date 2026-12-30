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

func ReserveHubCharge(h HubCharge, dailyLimit, globalLimit int) error {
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
		err = tx.Model(&HubCharge{}).Select(`COALESCE(SUM(CASE WHEN state = 'held' THEN reserved ELSE 0 END),0) AS wallet,
 COALESCE(SUM(CASE WHEN state = 'held' AND token_id = ? THEN reserved ELSE 0 END),0) AS key_held,
 COALESCE(SUM(CASE WHEN created_at >= ? THEN CASE WHEN state = 'held' THEN reserved ELSE charge END ELSE 0 END),0) AS spent`, h.TokenID, day).Where("user_id = ? AND (created_at >= ? OR state = ?)", h.UserID, day, "held").Scan(&totals).Error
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
		err = tx.Model(&HubCharge{}).Select(`COALESCE(SUM(CASE WHEN state IN ('held','waived') THEN reserved ELSE charge END),0)`).Where("created_at >= ? OR state = ?", day, "held").Scan(&exposure).Error
		if err != nil {
			return err
		}
		if exposure < 0 || exposure > int64(globalLimit-h.Reserved) {
			return ErrHubExposure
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
	if charge < 0 || confirmedCost < 0 || confirmedCost > charge {
		return ErrHubBudget
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var h HubCharge
		if err := tx.Where("id = ?", id).First(&h).Error; err != nil {
			return err
		}
		if h.State != "held" || charge > h.Reserved || charge > 0 && (h.ProviderID == nil || confirmedCost == 0) {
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
		result := tx.Model(&h).Where("state = ?", "held").Updates(map[string]any{"state": state, "charge": charge, "usage": usage, "confirmed_cost": confirmedCost})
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
	query := DB.Where("state = ? AND created_at <= ? AND id > ?", "held", before, after)
	if stagedOnly {
		query = query.Where("provider_id IS NOT NULL").Not(map[string]any{"usage": ""})
	}
	err := query.Order("id").Limit(25).Find(&rows).Error
	return rows, err
}

// Waivers do not mutate wallet balances. The conditional update competes
// with settlement's final CAS: a losing debit rolls back in its entirety.
func WaiveHubCharge(id string) error {
	result := DB.Model(&HubCharge{}).Where("id = ? AND state = ?", id, "held").Update("state", "waived")
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrHubDuplicate
	}
	return nil
}
