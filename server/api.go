package main

import (
	"context"
	"encoding/json"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	tosapp "github.com/LuYifei2011/tos-app-kit/go"
)

type sessionJob struct {
	*job
	owner   string
	touched time.Time
	refs    int
}
type registry struct {
	mu       sync.Mutex
	jobs     map[string]*sessionJob
	budget   atomic.Int64
	browsers atomic.Int32
}

func (r *registry) retire(s *sessionJob) {
	if !s.retired {
		s.mu.Lock()
		s.retired = true
		if s.cancel != nil {
			s.cancel()
		}
		s.mu.Unlock()
	}
	if s.refs == 0 {
		r.budget.Add(-s.spent)
		delete(r.jobs, s.counts.ID)
	}
}
func (r *registry) discard(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s := r.jobs[id]; s != nil {
		r.retire(s)
	}
}
func (r *registry) reap(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			r.mu.Lock()
			for _, s := range r.jobs {
				if s.refs == 0 && now.Sub(s.touched) > 30*time.Minute {
					r.retire(s)
				}
			}
			r.mu.Unlock()
		}
	}
}
func (r *registry) start(owner string, roots []item) (progress, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.jobs == nil {
		r.jobs = map[string]*sessionJob{}
	}
	for _, s := range r.jobs {
		if s.owner == owner {
			r.retire(s)
		}
	}
	if len(r.jobs) >= 6 {
		return progress{}, &apiError{429, "BUSY"}
	}
	j := newJob(roots, &r.budget)
	r.jobs[j.counts.ID] = &sessionJob{job: j, owner: owner, touched: time.Now()}
	return j.status(), nil
}
func (r *registry) acquire(id, owner string) (*job, func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.jobs[id]
	if s == nil || s.owner != owner || s.retired {
		return nil, nil
	}
	s.refs++
	return s.job, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		s.refs--
		s.touched = time.Now()
		if s.retired {
			r.retire(s)
		}
	}
}
func resolve(roots []item, requested []string) ([]item, error) {
	if len(requested) == 0 || len(requested) > 128 {
		return nil, &apiError{400, "INVALID_ROOTS"}
	}
	var selected []item
	slices.Sort(requested)
	for _, p := range requested {
		if p == "" || p == "/" || path.Clean(p) != p || !path.IsAbs(p) || len(p) > 4096 {
			return nil, &apiError{400, "INVALID_ROOTS"}
		}
		if slices.ContainsFunc(selected, func(s item) bool { return s.Path == p || strings.HasPrefix(p, s.Path+"/") }) {
			continue
		}
		var found bool
		entry := item{Path: p, Name: path.Base(p), Dir: true}
		for _, r := range roots {
			if r.Path == p {
				entry = r
				found = true
				break
			}
			if strings.HasPrefix(p, r.Path+"/") {
				found = true
				for _, name := range strings.Split(strings.TrimPrefix(p, r.Path+"/"), "/") {
					if !visibleName(name) {
						return nil, &apiError{409, "INVALID_ROOTS"}
					}
				}
			}
		}
		if !found {
			return nil, &apiError{409, "INVALID_ROOTS"}
		}
		selected = append(selected, entry)
	}
	return selected, nil
}

type payload struct {
	ID    string   `json:"id"`
	Paths []string `json:"paths"`
	Path  string   `json:"path"`
	Query query    `json:"query"`
}

func (a *application) handle(w http.ResponseWriter, r *http.Request, p, owner string) error {
	var req payload
	if err := tosapp.DecodeJSON(w, r, &req, 128<<10); err != nil {
		return &apiError{400, "INVALID_REQUEST"}
	}
	ctx := r.Context()
	if p == "/api/browse" || p == "/api/start" {
		src := a.source(r)
		roots, err := src.Roots(ctx)
		if err != nil {
			return err
		}
		if p == "/api/start" {
			selected, err := resolve(roots, req.Paths)
			if err != nil {
				return err
			}
			status, err := a.jobs.start(owner, selected)
			if err != nil {
				return err
			}
			tosapp.WriteJSON(w, 200, status)
			return nil
		}
		if req.Path != "" {
			defer a.jobs.browsers.Add(-1)
			if a.jobs.browsers.Add(1) > 2 {
				return &apiError{429, "BUSY"}
			}
			ctx, cancel := context.WithTimeout(ctx, 105*time.Second)
			defer cancel()
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(115 * time.Second))
			if _, err := resolve(roots, []string{req.Path}); err != nil {
				return err
			}
			roots = []item{}
			err = src.List(ctx, req.Path, func(items []item) error {
				for _, it := range items {
					if it.Dir {
						if len(roots) >= 10000 {
							return &apiError{409, "BROWSE_LIMIT"}
						}
						roots = append(roots, it)
					}
				}
				return nil
			})
			if err != nil {
				return err
			}
			slices.SortFunc(roots, func(a, b item) int { return strings.Compare(a.Name, b.Name) })
		}
		tosapp.WriteJSON(w, 200, roots)
		return nil
	}
	j, release := a.jobs.acquire(req.ID, owner)
	if j == nil {
		return &apiError{404, "EXPIRED"}
	}
	defer release()
	// Re-check the active share list before returning cached metadata, including
	// status paths. A session may survive a share permission change.
	if p != "/api/stop" && !a.dev {
		shares, err := a.source(r).Roots(ctx)
		if err != nil {
			return err
		}
		if _, err := resolve(shares, slices.Clone(j.roots)); err != nil {
			a.jobs.discard(req.ID)
			return &apiError{403, "SHARE_REVOKED"}
		}
	}
	switch p {
	case "/api/stop":
		j.stop()
		tosapp.WriteJSON(w, 200, struct{}{})
		return nil
	case "/api/status":
	case "/api/tree":
		branches, err := j.tree(ctx, req.Query)
		if err != nil {
			return err
		}
		tosapp.WriteJSON(w, 200, map[string]any{"branches": branches})
		return nil
	case "/api/view":
		view, err := j.view(ctx, req.Query)
		if err != nil {
			return err
		}
		tosapp.WriteJSON(w, 200, view)
		return nil
	case "/api/run", "/api/compare":
		duplicate := p == "/api/compare"
		operation, err := j.begin(ctx, duplicate)
		if err != nil {
			return err
		}
		// Bind credentials and reads to the lifetime of this request. Whitespace
		// keeps streaming gateways active without changing the final JSON payload.
		rc := http.NewResponseController(w)
		_ = rc.SetWriteDeadline(time.Now().Add(24 * time.Hour))
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("X-Accel-Buffering", "no")
		src := a.source(r)
		done := make(chan struct{})
		go func() { defer close(done); j.run(operation, src, duplicate) }()
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				j.mu.Lock()
				status := j.statusLocked()
				if j.retired {
					status = progress{ID: status.ID, Phase: "cancelled"}
				}
				j.mu.Unlock()
				_ = json.NewEncoder(w).Encode(status)
				return nil
			case <-ticker.C:
				if _, err := w.Write([]byte(" \n")); err != nil || rc.Flush() != nil {
					j.stop()
					<-done
					return nil
				}
			case <-ctx.Done():
				j.stop()
				<-done
				return nil
			}
		}
	default:
		return &apiError{404, "ENDPOINT_NOT_FOUND"}
	}
	tosapp.WriteJSON(w, 200, j.status())
	return nil
}
