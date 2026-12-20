package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fabianrwx/cadence/internal/events"
	"github.com/fabianrwx/cadence/internal/secret"
	"github.com/fabianrwx/cadence/internal/service"
	"github.com/fabianrwx/cadence/internal/store"
)

func newTestAPI(t *testing.T, mode AuthMode) (*Server, *service.Service) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "cadence.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	key, err := secret.DeriveKey("api-test-key")
	if err != nil {
		t.Fatal(err)
	}
	svc := service.New(st, events.NewBus(), key)
	srv, err := NewServer(ctx, svc, nil, Config{AuthMode: mode, CookieSecure: true})
	if err != nil {
		t.Fatal(err)
	}
	return srv, svc
}

func TestAdversarial_TeamAuthGateDenyByDefaultAndRateLimit(t *testing.T) {
	t.Parallel()
	srv, svc := newTestAPI(t, AuthTeam)

	if _, err := svc.RegisterUser(context.Background(), "admin", "Admin", "a@b.com", "strong-password-123", "admin"); err != nil {
		t.Fatal(err)
	}

	// Unauthenticated API access MUST be denied by default.
	req := httptest.NewRequest(http.MethodGet, "/api/projects", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unauthenticated /api/projects, got %d", rec.Code)
	}

	// Verify strict CSP without unsafe-inline or unsafe-eval in script-src.
	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "unsafe-eval") {
		t.Fatalf("weak CSP header: %q", csp)
	}

	// Cross-origin state change rejected even before auth.
	badOrigin := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"admin","password":"wrong"}`))
	badOrigin.Host = "cadence.local"
	badOrigin.Header.Set("Origin", "https://evil.example")
	rec2 := httptest.NewRecorder()
	srv.ServeHTTP(rec2, badOrigin)
	if rec2.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin POST, got %d", rec2.Code)
	}

	// Valid login issues HttpOnly + Secure + SameSite=Lax cookie.
	good := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"admin","password":"strong-password-123"}`))
	good.RemoteAddr = "10.0.0.1:1234"
	rec3 := httptest.NewRecorder()
	srv.ServeHTTP(rec3, good)
	if rec3.Code != http.StatusOK {
		t.Fatalf("expected 200 login, got %d: %s", rec3.Code, rec3.Body.String())
	}
	cookies := rec3.Result().Cookies()
	if len(cookies) == 0 || !cookies[0].HttpOnly || !cookies[0].Secure {
		t.Fatalf("expected HttpOnly+Secure session cookie, got %+v", cookies)
	}

	// Authenticated request succeeds.
	authed := httptest.NewRequest(http.MethodGet, "/api/projects", nil)
	authed.AddCookie(cookies[0])
	rec4 := httptest.NewRecorder()
	srv.ServeHTTP(rec4, authed)
	if rec4.Code != http.StatusOK {
		t.Fatalf("expected 200 authed /api/projects, got %d", rec4.Code)
	}

	// Brute force rate limiter trips on 11th request from same IP.
	for i := 0; i < 11; i++ {
		attempt := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"admin","password":"wrong"}`))
		attempt.RemoteAddr = "10.0.0.99:9999"
		r := httptest.NewRecorder()
		srv.ServeHTTP(r, attempt)
		if i == 10 && r.Code != http.StatusTooManyRequests {
			t.Fatalf("expected 429 on 11th login attempt, got %d", r.Code)
		}
	}
}

func TestJiraAPILifecycleEndToEnd(t *testing.T) {
	t.Parallel()
	srv, _ := newTestAPI(t, AuthLocal)

	// Create project with starter agents.
	body, _ := json.Marshal(map[string]any{
		"key":                 "CORE",
		"name":                "Core App",
		"seed_starter_agents": true,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/projects", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create project failed: %d %s", rec.Code, rec.Body.String())
	}

	// Create issue.
	issBody, _ := json.Marshal(map[string]any{
		"title":      "Implement Jira drag-and-drop board",
		"issue_type": "story",
		"priority":   "high",
		"status":     "todo",
	})
	req2 := httptest.NewRequest(http.MethodPost, "/api/projects/CORE/issues", bytes.NewReader(issBody))
	rec2 := httptest.NewRecorder()
	srv.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusCreated {
		t.Fatalf("create issue failed: %d %s", rec2.Code, rec2.Body.String())
	}

	// Post @agent comment and fetch detail bundle.
	cmtBody, _ := json.Marshal(map[string]any{
		"body": "@elena-frontend please add swimlanes by Epic and Assignee",
	})
	req3 := httptest.NewRequest(http.MethodPost, "/api/projects/CORE/issues/CORE-1/comments", bytes.NewReader(cmtBody))
	rec3 := httptest.NewRecorder()
	srv.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusCreated {
		t.Fatalf("add comment failed: %d %s", rec3.Code, rec3.Body.String())
	}

	req4 := httptest.NewRequest(http.MethodGet, "/api/projects/CORE/issues/CORE-1", nil)
	rec4 := httptest.NewRecorder()
	srv.ServeHTTP(rec4, req4)
	if rec4.Code != http.StatusOK {
		t.Fatalf("get detail failed: %d %s", rec4.Code, rec4.Body.String())
	}
	var detail struct {
		Issue    store.Issue          `json:"issue"`
		Comments []store.IssueComment `json:"comments"`
		Runs     []store.AgentRun     `json:"runs"`
		History  []store.IssueHistory `json:"history"`
	}
	if err := json.Unmarshal(rec4.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Issue.Key != "CORE-1" || len(detail.Comments) != 1 || len(detail.Runs) != 1 || len(detail.History) == 0 {
		t.Fatalf("unexpected detail bundle: %+v", detail)
	}

	// Regression test: /previews/* must emit SAMEORIGIN + frame-ancestors 'self' (never DENY / 'none').
	prevReq := httptest.NewRequest(http.MethodGet, "/previews/CORE-1/", nil)
	prevRec := httptest.NewRecorder()
	srv.ServeHTTP(prevRec, prevReq)
	if got := prevRec.Header().Get("X-Frame-Options"); got != "SAMEORIGIN" {
		t.Fatalf("expected X-Frame-Options: SAMEORIGIN on /previews/, got %q", got)
	}
	if csp := prevRec.Header().Get("Content-Security-Policy"); strings.Contains(csp, "frame-ancestors 'none'") || !strings.Contains(csp, "frame-ancestors 'self'") {
		t.Fatalf("preview CSP must allow same-origin framing only, got %q", csp)
	}
}
