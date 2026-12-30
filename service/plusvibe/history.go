package plusvibe

import (
	"context"
	"io"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

type historyResult uint8

const (
	historyPending historyResult = iota
	historyConflict
	historyMatched
)

// x-pv-cost-rub is only an estimate. Confirm the actual pinned purchase, even
// for SSE, using the provider's own opaque identifier, never a client identifier.
func (r *Relay) checkHistory(parent context.Context, id string, u usage, expected int, l lane) historyResult {
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	for _, delay := range []time.Duration{0, 300 * time.Millisecond, time.Second, 2 * time.Second} {
		if delay > 0 {
			select {
			case <-ctx.Done():
				return historyPending
			case <-time.After(delay):
			}
		}
		res, err := r.request(ctx, "GET", "/generations?request_id="+id, nil, false)
		if err != nil {
			return historyPending
		}
		raw, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
		res.Body.Close()
		if err != nil || len(raw) >= 64<<10 || res.StatusCode != 200 {
			return historyPending
		}
		var history struct {
			Data []struct {
				ID         string            `json:"request_id"`
				Model      string            `json:"model"`
				Route      string            `json:"route"`
				Address    string            `json:"address_as"`
				Status     string            `json:"status"`
				Prompt     *int              `json:"prompt_tokens"`
				Completion *int              `json:"completion_tokens"`
				Total      *int              `json:"total_tokens"`
				Cost       common.RawMessage `json:"cost_rub"`
			}
		}
		if common.Unmarshal(raw, &history) != nil {
			return historyPending
		}
		if len(history.Data) == 0 {
			continue
		}
		if len(history.Data) != 1 || history.Data[0].ID != id {
			return historyConflict
		}
		row := history.Data[0]
		if row.Status != "completed" {
			return historyPending
		}
		if row.Model != l.Name && row.Model != l.API || row.Route != "garnet" || row.Address != l.pin() {
			return historyConflict
		}
		input := u.Input + u.Read + u.Write
		if row.Prompt == nil || *row.Prompt != input || row.Completion == nil || *row.Completion != u.Output || row.Total == nil || *row.Total != input+u.Output {
			return historyConflict
		}
		cost := string(row.Cost)
		if len(cost) > 24 || strings.Trim(cost, "0123456789.") != "" {
			return historyConflict
		}
		billed, err := decimal.NewFromString(cost)
		if err != nil || !billed.Equal(decimal.New(int64(expected), -8)) {
			return historyConflict
		}
		return historyMatched
	}
	return historyPending
}

func providerID(value string) string {
	id, err := uuid.Parse(value)
	if err != nil || id == uuid.Nil || id.String() != value {
		return ""
	}
	return value
}
