package plusvibe

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

var operationID = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Control is deliberately not mounted on the client router. The private
// runtime directory belongs to the local operator (systemd RuntimeDirectory).
func (r *Relay) startControl(ctx context.Context) error {
	dir := os.Getenv("HUB_PLUSVIBE_CONTROL_DIR")
	if dir == "" {
		return nil
	}
	info, err := os.Lstat(dir)
	if err != nil || !filepath.IsAbs(dir) || !info.IsDir() || info.Mode().Perm() != 0700 {
		return errors.New("private control directory required")
	}
	path := filepath.Join(dir, "control.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	server := &http.Server{Handler: http.HandlerFunc(r.control), ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 8192}
	context.AfterFunc(ctx, func() { _ = server.Close() })
	go func() {
		if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			common.SysError(common.LogText("PlusVibe local control unavailable"))
		}
	}()
	return nil
}

func (r *Relay) control(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if req.ContentLength != 0 || req.Header.Get("Origin") != "" {
		w.WriteHeader(400)
		return
	}
	var result any
	switch req.Method + " " + req.URL.Path {
	case "GET /status":
		b := r.current.Load()
		risks, err := model.HubRouteRisks(model.DB)
		if err != nil {
			w.WriteHeader(503)
			return
		}
		parallel := make(map[string]int)
		if b != nil && !r.monitor {
			for _, q := range b.Quotes {
				parallel[q.Route] = risks[q.Route].ParallelLimit(q.Policy.RoutePending * units)
			}
		}
		result = map[string]any{"route_parallel_limit": parallel, "route_risk": risks, "read_only": r.monitor, "paused": r.pause.Load() != nil, "fresh_and_active": r.active(b), "book": b,
			"anti_abuse": map[string]uint64{"throttled": r.guard.throttled.Load(), "access_denied": r.guard.denied.Load(), "oversized": r.guard.oversized.Load(), "exposure_stops": r.guard.budgetStops.Load()},
		}
	case "GET /pending":
		after := req.URL.Query().Get("after")
		if after != "" && !operationID.MatchString(after) {
			w.WriteHeader(400)
			return
		}
		rows, err := model.PendingHubCharges(after, time.Now().Unix(), false)
		if err != nil {
			w.WriteHeader(503)
			return
		}
		result = rows
	case "POST /pause", "POST /reload", "POST /resume":
		if req.Header.Get("X-Hub-Confirm") != req.URL.Path {
			w.WriteHeader(403)
			return
		}
		if req.URL.Path == "/pause" {
			r.pause.Store(&pauseMarker{})
		} else {
			before := r.pause.Load()
			if err := r.refresh(req.Context()); err != nil {
				w.WriteHeader(503)
				return
			}
			if req.URL.Path == "/resume" && !r.pause.CompareAndSwap(before, nil) {
				w.WriteHeader(409)
				return
			}
		}
		common.SysLog(common.LogText("PlusVibe operator action: %s", req.URL.Path))
		w.WriteHeader(204)
		return
	case "POST /recheck", "POST /waive":
		id := req.URL.Query().Get("id")
		if r.monitor || !operationID.MatchString(id) || req.Header.Get("X-Hub-Confirm") != req.URL.Path+":"+id {
			w.WriteHeader(403)
			return
		}
		var h model.HubCharge
		if model.DB.Where("id = ? AND state IN ('held','disputed') AND created_at <= ?", id, time.Now().Add(-reviewAge).Unix()).Take(&h).Error != nil {
			w.WriteHeader(409)
			return
		}
		common.SysLog(common.LogText("PlusVibe operator request: %s operation=%s", req.URL.Path, id))
		if req.URL.Path == "/waive" {
			// The operator accepts the loss. Preserve evidence and never permit a later debit.
			if r.pause.Load() == nil || model.WaiveHubCharge(id) != nil {
				w.WriteHeader(409)
				return
			}
		} else if !r.reconcile(req.Context(), h) {
			w.WriteHeader(409)
			return
		}
		common.SysLog(common.LogText("PlusVibe operator completed: %s operation=%s", req.URL.Path, id))
		w.WriteHeader(204)
		return
	default:
		w.WriteHeader(404)
		return
	}
	raw, err := common.Marshal(result)
	if err != nil {
		w.WriteHeader(500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(raw)
}
