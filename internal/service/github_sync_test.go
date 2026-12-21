package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/fabianrwx/cadence/internal/domain"
)

func TestBidirectionalGitHubIssueImportAndPRReviewLoop(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc := newTestService(t)

	var mu sync.Mutex
	var postedComments []string

	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ghp_test_sync_token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/app/issues":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"number":   42,
					"title":    "Fix webhook signature timing leak",
					"body":     "Use hmac.Equal for signature checks.",
					"state":    "open",
					"html_url": "https://github.com/acme/app/issues/42",
					"user":     map[string]any{"login": "octocat"},
					"labels":   []map[string]any{{"name": "cadence"}, {"name": "bug"}},
				},
				{
					"number":       99,
					"title":        "PR entry must be skipped",
					"state":        "open",
					"html_url":     "https://github.com/acme/app/pull/99",
					"pull_request": map[string]any{"url": "https://api.github.com/repos/acme/app/pulls/99"},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/app/issues/42/comments":
			var body struct {
				Body string `json:"body"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			postedComments = append(postedComments, body.Body)
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":1}`))
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/app/pulls/7/reviews":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"id":       101,
					"state":    "CHANGES_REQUESTED",
					"body":     "Please add a unit test for empty secrets.",
					"html_url": "https://github.com/acme/app/pull/7#pullrequestreview-101",
					"user":     map[string]any{"login": "reviewer1"},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/app/pulls/7/comments":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"id":       202,
					"body":     "Return 401 instead of 500 here.",
					"path":     "internal/api/server.go",
					"line":     42,
					"html_url": "https://github.com/acme/app/pull/7#discussion_r202",
					"user":     map[string]any{"login": "reviewer1"},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ghSrv.Close()
	svc.SetGitHubBaseURL(ghSrv.URL)

	proj, err := svc.CreateProject(ctx, CreateProjectInput{
		Key:               "GHB",
		Name:              "GitHub Sync App",
		RepoURL:           "https://github.com/acme/app.git",
		GitToken:          "ghp_test_sync_token",
		SeedStarterAgents: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Create an Epic with an open GitHub PR #7 and an issue assigned to @marcus-backend.
	u, err := svc.EnsureLocalUser(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ep, err := svc.CreateEpic(ctx, proj.Key, u.ID, CreateEpicInput{Title: "Webhook Security"})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Store().UpdateEpicIntegration(ctx, proj.ID, ep.ID, "pr_open", 7, "https://github.com/acme/app/pull/7", "open", "", ""); err != nil {
		t.Fatal(err)
	}
	agents, _ := svc.Store().ListAgents(ctx, proj.ID)
	var marcusID string
	for _, a := range agents {
		if a.Handle == "marcus-backend" {
			marcusID = a.ID
		}
	}
	epicIss, err := svc.CreateIssue(ctx, proj.Key, u.ID, CreateIssueInput{
		EpicID:          ep.ID,
		Title:           "Verify HMAC signatures",
		Status:          domain.StatusInReview,
		AssignedAgentID: marcusID,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Pass 1: imports GH #42 (skipping PR #99), posts ack comment to GitHub,
	// pulls PR #7 review + inline comment, and wakes @marcus-backend!
	res1, err := svc.SyncProjectGitHub(ctx, proj.Key, "local")
	if err != nil {
		t.Fatalf("SyncProjectGitHub pass 1 failed: %v", err)
	}
	if res1.ImportedIssues != 1 || res1.ImportedReviews != 2 || res1.WokenAgents != 2 {
		t.Fatalf("unexpected sync pass 1 result: %+v", res1)
	}

	imported, err := svc.Store().GetIssueByGitHubNumber(ctx, proj.ID, 42)
	if err != nil || imported.IssueType != domain.IssueTypeBug || imported.GitHubIssueURL != "https://github.com/acme/app/issues/42" {
		t.Fatalf("unexpected imported GH issue: %+v err=%v", imported, err)
	}

	mu.Lock()
	if len(postedComments) != 1 || !strings.Contains(postedComments[0], imported.Key) {
		mu.Unlock()
		t.Fatalf("expected 1 tracking comment posted back to GitHub with %s, got %+v", imported.Key, postedComments)
	}
	mu.Unlock()

	comments, err := svc.Store().ListComments(ctx, epicIss.ID)
	if err != nil || len(comments) != 2 {
		t.Fatalf("expected 2 PR review comments on %s, got %d err=%v", epicIss.Key, len(comments), err)
	}
	if comments[1].FilePath != "internal/api/server.go" || comments[1].LineNumber != 42 {
		t.Fatalf("expected inline file/line preserved on PR review comment, got %+v", comments[1])
	}
	runs, err := svc.Store().ListRunsByIssue(ctx, epicIss.ID)
	if err != nil || len(runs) != 2 {
		t.Fatalf("expected 2 queued directive runs for @marcus-backend, got %d err=%v", len(runs), err)
	}

	// Pass 2: 100% idempotent — no duplicate issues, comments, or agent wakeups!
	res2, err := svc.SyncProjectGitHub(ctx, proj.Key, "local")
	if err != nil {
		t.Fatalf("SyncProjectGitHub pass 2 failed: %v", err)
	}
	if res2.ImportedIssues != 0 || res2.SkippedExisting != 1 || res2.ImportedReviews != 0 || res2.WokenAgents != 0 {
		t.Fatalf("expected idempotent pass 2, got %+v", res2)
	}

	// Fail-closed host allowlist blocks sync when github.com is removed.
	emptyHosts := []string{}
	if _, err := svc.UpdateProject(ctx, proj.Key, UpdateProjectInput{AllowedHosts: &emptyHosts}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SyncProjectGitHub(ctx, proj.Key, "local"); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation when host removed from allowed_hosts, got %v", err)
	}
}
