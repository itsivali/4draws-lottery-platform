package api

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/httpx"
)

// The public health report (GET /v1/health) behind the status page on api.4draws.co.ke: one word for each part of
// the service and nothing else (no addresses, versions of dependencies, errors or timings that would help an
// attacker). It is computed at most once every healthCacheFor, so calling it in a loop costs the database nothing.

const (
	healthCacheFor   = 10 * time.Second
	healthTimeout    = 2 * time.Second
	jobsHealthyAfter = 15 * time.Minute // the draw scheduler runs every 5 minutes
)

// Component is one part of the service and whether it works.
type Component struct {
	Name   string `json:"name"`
	Status string `json:"status"` // operational or down
}

// HealthReport is the public health report.
type HealthReport struct {
	Status     string      `json:"status"` // operational, degraded or down
	Components []Component `json:"components"`
	CheckedAt  time.Time   `json:"checked_at"`
}

// Health checks the API's dependencies for the status page.
type Health struct {
	pool  *pgxpool.Pool
	cache interface{ Ping(context.Context) error }

	mu   sync.Mutex
	last HealthReport
}

// NewHealth returns a Health; cache may be nil (no cache component).
func NewHealth(pool *pgxpool.Pool, cache interface{ Ping(context.Context) error }) *Health {
	return &Health{pool: pool, cache: cache}
}

// Report returns the health report, computed afresh at most once every healthCacheFor.
func (hc *Health) Report(ctx context.Context) HealthReport {
	hc.mu.Lock()
	defer hc.mu.Unlock()
	now, _ := clock.Wall{}.Now(ctx, nil) // the wall clock never fails; this is not business time
	if now.Sub(hc.last.CheckedAt) < healthCacheFor {
		return hc.last
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), healthTimeout)
	defer cancel()
	word := func(ok bool) string {
		if ok {
			return "operational"
		}
		return "down"
	}
	r := HealthReport{Components: []Component{{Name: "API", Status: "operational"}}, CheckedAt: now.UTC()}
	dbOK := hc.pool.Ping(ctx) == nil
	r.Components = append(r.Components, Component{Name: "Database", Status: word(dbOK)})
	if hc.cache != nil {
		r.Components = append(r.Components, Component{Name: "Cache", Status: word(hc.cache.Ping(ctx) == nil)})
	}
	jobsOK := false
	if dbOK {
		var ago float64
		err := hc.pool.QueryRow(ctx, `SELECT coalesce(extract(epoch FROM now() - max(finalized_at)), 1e9)::float8
			FROM river.river_job WHERE kind = 'draws.schedule' AND state = 'completed'`).Scan(&ago)
		jobsOK = err == nil && ago < jobsHealthyAfter.Seconds()
	}
	r.Components = append(r.Components, Component{Name: "Background jobs", Status: word(jobsOK)})
	down := 0
	for _, c := range r.Components {
		if c.Status != "operational" {
			down++
		}
	}
	switch {
	case !dbOK:
		r.Status = "down"
	case down > 0:
		r.Status = "degraded"
	default:
		r.Status = "operational"
	}
	hc.last = r
	return r
}

func (h *handlers) health(w http.ResponseWriter, r *http.Request) {
	if h.Health == nil {
		unavailable(w, "The health report")
		return
	}
	rep := h.Health.Report(r.Context())
	code := http.StatusOK
	if rep.Status == "down" {
		code = http.StatusServiceUnavailable
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, code, rep)
}
