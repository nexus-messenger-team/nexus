package health

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/iliaatmazhitov/nexus/internal/httpx"
)

var (
	ErrInvalidTimeout = errors.New("invalid timeout")
	ErrInvalidCheck   = errors.New("invalid check")
)

type Check struct {
	Name string
	Run  func(context.Context) error
}
type Health struct {
	mu           sync.RWMutex
	ready        bool
	checkTimeout time.Duration
	checks       []Check
}

type statusResponse struct {
	Status string `json:"status"`
}

func New(checkTimeout time.Duration, checks ...Check) (*Health, error) {
	if checkTimeout <= 0 {
		return nil, ErrInvalidTimeout
	}

	names := make(map[string]bool, len(checks))
	for _, check := range checks {
		if check.Name == "" {
			return nil, ErrInvalidCheck
		}
		if check.Run == nil {
			return nil, ErrInvalidCheck
		}
		if _, exists := names[check.Name]; exists {
			return nil, ErrInvalidCheck
		}
		names[check.Name] = true
	}

	return &Health{
		checkTimeout: checkTimeout,
		checks:       slices.Clone(checks),
	}, nil
}

func (h *Health) SetReady(ready bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ready = ready
}

func (h *Health) Live(w http.ResponseWriter, r *http.Request) {
	httpx.WriteJSON(r.Context(), w, http.StatusOK, statusResponse{
		Status: "ok",
	})
}

func (h *Health) Ready(w http.ResponseWriter, r *http.Request) {
	h.mu.RLock()
	ready := h.ready
	h.mu.RUnlock()
	if !ready {
		writeNotReady(w, r)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), h.checkTimeout)
	defer cancel()

	var checkErr error

	for _, check := range h.checks {
		checkErr = ctx.Err()
		if checkErr != nil {
			break
		}

		checkErr = check.Run(ctx)
		if checkErr != nil {
			break
		}
	}

	h.mu.RLock()
	if !h.ready {
		h.mu.RUnlock()
		writeNotReady(w, r)
		return
	}
	defer h.mu.RUnlock()

	if checkErr == nil {
		checkErr = ctx.Err()
	}

	if checkErr != nil {
		httpx.SetRequestError(r.Context(), "dependency_unavailable", nil)
		httpx.WriteError(r.Context(), w, http.StatusServiceUnavailable, "dependency_unavailable", "service dependency is unavailable")
		return
	}

	httpx.WriteJSON(r.Context(), w, http.StatusOK, statusResponse{
		Status: "ready",
	})
}

func writeNotReady(w http.ResponseWriter, r *http.Request) {
	httpx.SetRequestError(r.Context(), "not_ready", nil)
	httpx.WriteError(r.Context(), w, http.StatusServiceUnavailable, "not_ready", "service is starting or shutting down")
}
