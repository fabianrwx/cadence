// Package api exposes Cadence's thin HTTP/JSON REST API, live SSE stream,
// embedded SPA handler, and deny-by-default security middleware.
package api

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/fabianrwx/cadence/internal/broker"
	"github.com/fabianrwx/cadence/internal/orchestrator"
	"github.com/fabianrwx/cadence/internal/preview"
	"github.com/fabianrwx/cadence/internal/reconciler"
	"github.com/fabianrwx/cadence/internal/runner"
	"github.com/fabianrwx/cadence/internal/store"
)

type ctxKey string

const userCtxKey ctxKey = "cadence_user"

// AuthMode controls whether Cadence runs in single-user local mode or
// multi-user authenticated team mode.
type AuthMode string

const (
	AuthLocal AuthMode = "local"
	AuthTeam  AuthMode = "team"
)

// Config holds HTTP server security and runtime configuration.
type Config struct {
	AuthMode        AuthMode
	CookieSecure    bool
	TrustProxy      bool
	LoopbackBaseURL string
	SessionTTL      time.Duration
	Runs            *runner.Manager
	Reconciler      *reconciler.Reconciler
	Orchestrator    *orchestrator.Orchestrator
	Previews        *preview.Manager
	Broker          *broker.Broker
}

func currentUser(ctx context.Context) (store.User, bool) {
	u, ok := ctx.Value(userCtxKey).(store.User)
	return u, ok
}

// withSecurityHeaders enforces strict security headers and CSP with zero
// 'unsafe-inline' or 'unsafe-eval' in script-src. Preview proxy routes
// (/previews/*) receive SAMEORIGIN + frame-ancestors 'self' so Cadence can
// safely embed ephemeral local app previews while still blocking clickjacking.
func withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		if strings.HasPrefix(r.URL.Path, "/previews/") {
			h.Set("X-Frame-Options", "SAMEORIGIN")
			h.Set("Referrer-Policy", "no-referrer")
			h.Set("Content-Security-Policy", "frame-ancestors 'self'")
			next.ServeHTTP(w, r)
			return
		}
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Content-Security-Policy",
			"default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; connect-src 'self'; frame-src 'self' http://127.0.0.1:* http://localhost:*; frame-ancestors 'none'; base-uri 'self'")
		next.ServeHTTP(w, r)
	})
}

// loginLimiter is a per-IP fixed-window rate limiter protecting public auth
// endpoints, with bounded memory pruning and optional trusted-proxy IP extraction.
type loginLimiter struct {
	mu         sync.Mutex
	buckets    map[string]*rateBucket
	limit      int
	window     time.Duration
	trustProxy bool
	lastPrune  time.Time
}

type rateBucket struct {
	count   int
	resetAt time.Time
}

func newLoginLimiter(limit int, window time.Duration, trustProxy bool) *loginLimiter {
	return &loginLimiter{
		buckets:    make(map[string]*rateBucket),
		limit:      limit,
		window:     window,
		trustProxy: trustProxy,
		lastPrune:  time.Now(),
	}
}

func extractClientIP(r *http.Request, trustProxy bool) string {
	if trustProxy {
		if cf := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); cf != "" {
			return cf
		}
		if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
			if first, _, _ := strings.Cut(xff, ","); strings.TrimSpace(first) != "" {
				return strings.TrimSpace(first)
			}
		}
		if xr := strings.TrimSpace(r.Header.Get("X-Real-IP")); xr != "" {
			return xr
		}
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil && host != "" {
		return host
	}
	return r.RemoteAddr
}

func (l *loginLimiter) Allow(r *http.Request) bool {
	ip := extractClientIP(r, l.trustProxy)
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.buckets) > 256 || now.Sub(l.lastPrune) > l.window {
		for k, b := range l.buckets {
			if now.After(b.resetAt) {
				delete(l.buckets, k)
			}
		}
		l.lastPrune = now
	}
	b, ok := l.buckets[ip]
	if !ok || now.After(b.resetAt) {
		l.buckets[ip] = &rateBucket{count: 1, resetAt: now.Add(l.window)}
		return true
	}
	if b.count >= l.limit {
		return false
	}
	b.count++
	return true
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func decodeJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 2<<20))
	return dec.Decode(dst)
}

// verifySameOrigin blocks cross-site state changes when cookies authenticate requests.
func verifySameOrigin(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	// Check Sec-Fetch-Site when present (modern browsers always send it).
	if sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))); sfs != "" {
		if sfs != "same-origin" && sfs != "none" {
			return false
		}
	}
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
		expectedHTTP := "http://" + r.Host
		expectedHTTPS := "https://" + r.Host
		if !strings.EqualFold(origin, expectedHTTP) && !strings.EqualFold(origin, expectedHTTPS) {
			return false
		}
	}
	return true
}
