// Package github provides a minimal, zero-dependency GitHub REST client for
// idempotent consolidated Epic PR creation and PR merge-state synchronization.
package github

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	DefaultAPIBaseURL = "https://api.github.com"
	APIVersion        = "2022-11-28"
)

// PullRequest is the subset of GitHub's PR payload Cadence tracks.
type PullRequest struct {
	Number  int    `json:"number"`
	HTMLURL string `json:"html_url"`
	State   string `json:"state"`
	Merged  bool   `json:"merged"`
	Head    string `json:"-"`
	Base    string `json:"-"`
}

type Label struct {
	Name string `json:"name"`
}

type Actor struct {
	Login string `json:"login"`
}

// Issue represents a GitHub repository issue (excluding pull requests).
type Issue struct {
	Number      int             `json:"number"`
	Title       string          `json:"title"`
	Body        string          `json:"body"`
	State       string          `json:"state"`
	HTMLURL     string          `json:"html_url"`
	User        Actor           `json:"user"`
	Labels      []Label         `json:"labels"`
	PullRequest json.RawMessage `json:"pull_request,omitempty"`
}

// PullRequestReview represents one submitted PR review (e.g. CHANGES_REQUESTED).
type PullRequestReview struct {
	ID          int64  `json:"id"`
	State       string `json:"state"`
	Body        string `json:"body"`
	HTMLURL     string `json:"html_url"`
	User        Actor  `json:"user"`
	SubmittedAt string `json:"submitted_at"`
}

// PullRequestReviewComment represents one inline diff review comment on a PR.
type PullRequestReviewComment struct {
	ID        int64  `json:"id"`
	Body      string `json:"body"`
	Path      string `json:"path"`
	Line      int    `json:"line"`
	OrigLine  int    `json:"original_line"`
	HTMLURL   string `json:"html_url"`
	User      Actor  `json:"user"`
	CreatedAt string `json:"created_at"`
}

// EffectiveState returns "merged" when Merged is true, otherwise GitHub's state ("open"/"closed").
func (p PullRequest) EffectiveState() string {
	if p.Merged {
		return "merged"
	}
	return strings.ToLower(strings.TrimSpace(p.State))
}

// Client is a GitHub REST client scoped to a single token.
type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

// NewClient constructs a GitHub REST client.
func NewClient(token, baseURL string) *Client {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultAPIBaseURL
	}
	return &Client{
		BaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		Token:   token,
		HTTP:    &http.Client{Timeout: 20 * time.Second},
	}
}

// EnsurePullRequest returns an existing open PR for head->base, or creates one.
func (c *Client) EnsurePullRequest(ctx context.Context, owner, repo, head, base, title, body string) (PullRequest, error) {
	owner = strings.TrimSpace(owner)
	repo = strings.TrimSpace(repo)
	head = strings.TrimSpace(head)
	base = strings.TrimSpace(base)
	if owner == "" || repo == "" || head == "" || base == "" {
		return PullRequest{}, fmt.Errorf("github: owner, repo, head and base are required")
	}

	if existing, found, err := c.findOpenPullRequest(ctx, owner, repo, head, base); err != nil {
		return PullRequest{}, err
	} else if found {
		existing.Head, existing.Base = head, base
		return existing, nil
	}

	payload := map[string]string{
		"title": title,
		"head":  head,
		"base":  base,
	}
	if body != "" {
		payload["body"] = body
	}
	raw, _ := json.Marshal(payload)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url("/repos/%s/%s/pulls", owner, repo), bytes.NewReader(raw))
	if err != nil {
		return PullRequest{}, fmt.Errorf("github: build create request: %w", err)
	}
	c.setHeaders(req)

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return PullRequest{}, fmt.Errorf("github: create pull request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnprocessableEntity {
		return PullRequest{}, fmt.Errorf("github: cannot open PR %s -> %s: %s", head, base, readErrorBody(resp.Body))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return PullRequest{}, fmt.Errorf("github: create pull request: unexpected status %d: %s", resp.StatusCode, readErrorBody(resp.Body))
	}

	var created PullRequest
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&created); err != nil {
		return PullRequest{}, fmt.Errorf("github: decode create response: %w", err)
	}
	created.Head, created.Base = head, base
	return created, nil
}

// GetPullRequest fetches a single PR by number so Cadence can detect when a
// consolidated Epic PR has been merged or closed on GitHub.
func (c *Client) GetPullRequest(ctx context.Context, owner, repo string, number int) (PullRequest, error) {
	owner = strings.TrimSpace(owner)
	repo = strings.TrimSpace(repo)
	if owner == "" || repo == "" || number <= 0 {
		return PullRequest{}, fmt.Errorf("github: owner, repo, and positive PR number are required")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url("/repos/%s/%s/pulls/%d", owner, repo, number), nil)
	if err != nil {
		return PullRequest{}, fmt.Errorf("github: build get request: %w", err)
	}
	c.setHeaders(req)

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return PullRequest{}, fmt.Errorf("github: get pull request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return PullRequest{}, fmt.Errorf("github: get pull request #%d: unexpected status %d: %s", number, resp.StatusCode, readErrorBody(resp.Body))
	}
	var pr PullRequest
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&pr); err != nil {
		return PullRequest{}, fmt.Errorf("github: decode get response: %w", err)
	}
	return pr, nil
}

func (c *Client) findOpenPullRequest(ctx context.Context, owner, repo, head, base string) (PullRequest, bool, error) {
	q := url.Values{}
	q.Set("state", "open")
	q.Set("head", owner+":"+head)
	q.Set("base", base)
	q.Set("per_page", "1")

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url("/repos/%s/%s/pulls?%s", owner, repo, q.Encode()), nil)
	if err != nil {
		return PullRequest{}, false, fmt.Errorf("github: build list request: %w", err)
	}
	c.setHeaders(req)

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return PullRequest{}, false, fmt.Errorf("github: list pull requests: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return PullRequest{}, false, fmt.Errorf("github: list pull requests: unexpected status %d", resp.StatusCode)
	}

	var prs []PullRequest
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&prs); err != nil {
		return PullRequest{}, false, fmt.Errorf("github: decode list response: %w", err)
	}
	if len(prs) == 0 {
		return PullRequest{}, false, nil
	}
	prs[0].Head, prs[0].Base = head, base
	return prs[0], true, nil
}

// ListIssues returns open non-PR GitHub issues, optionally filtered by label.
func (c *Client) ListIssues(ctx context.Context, owner, repo, label string) ([]Issue, error) {
	owner = strings.TrimSpace(owner)
	repo = strings.TrimSpace(repo)
	if owner == "" || repo == "" {
		return nil, fmt.Errorf("github: owner and repo are required")
	}
	q := url.Values{}
	q.Set("state", "open")
	q.Set("per_page", "50")
	if strings.TrimSpace(label) != "" {
		q.Set("labels", strings.TrimSpace(label))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url("/repos/%s/%s/issues?%s", owner, repo, q.Encode()), nil)
	if err != nil {
		return nil, fmt.Errorf("github: build list issues request: %w", err)
	}
	c.setHeaders(req)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("github: list issues: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("github: list issues: unexpected status %d: %s", resp.StatusCode, readErrorBody(resp.Body))
	}
	var all []Issue
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&all); err != nil {
		return nil, fmt.Errorf("github: decode issues: %w", err)
	}
	// GitHub's /issues endpoint includes pull requests; filter them out.
	out := make([]Issue, 0, len(all))
	for _, iss := range all {
		if len(iss.PullRequest) > 0 && string(iss.PullRequest) != "null" {
			continue
		}
		out = append(out, iss)
	}
	return out, nil
}

// CreateIssueComment posts a markdown comment on a GitHub issue or pull request.
func (c *Client) CreateIssueComment(ctx context.Context, owner, repo string, number int, body string) error {
	owner = strings.TrimSpace(owner)
	repo = strings.TrimSpace(repo)
	if owner == "" || repo == "" || number <= 0 || strings.TrimSpace(body) == "" {
		return fmt.Errorf("github: owner, repo, issue number, and body are required")
	}
	raw, _ := json.Marshal(map[string]string{"body": body})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url("/repos/%s/%s/issues/%d/comments", owner, repo, number), bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("github: build comment request: %w", err)
	}
	c.setHeaders(req)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("github: create issue comment: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("github: create issue comment #%d: unexpected status %d: %s", number, resp.StatusCode, readErrorBody(resp.Body))
	}
	return nil
}

// ListPullRequestReviews returns submitted reviews on a PR (e.g., CHANGES_REQUESTED).
func (c *Client) ListPullRequestReviews(ctx context.Context, owner, repo string, prNumber int) ([]PullRequestReview, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url("/repos/%s/%s/pulls/%d/reviews?per_page=50", owner, repo, prNumber), nil)
	if err != nil {
		return nil, fmt.Errorf("github: build list reviews request: %w", err)
	}
	c.setHeaders(req)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("github: list PR reviews: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("github: list PR #%d reviews: unexpected status %d: %s", prNumber, resp.StatusCode, readErrorBody(resp.Body))
	}
	var out []PullRequestReview
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&out); err != nil {
		return nil, fmt.Errorf("github: decode PR reviews: %w", err)
	}
	return out, nil
}

// ListPullRequestReviewComments returns inline file/line review comments on a PR.
func (c *Client) ListPullRequestReviewComments(ctx context.Context, owner, repo string, prNumber int) ([]PullRequestReviewComment, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url("/repos/%s/%s/pulls/%d/comments?per_page=50", owner, repo, prNumber), nil)
	if err != nil {
		return nil, fmt.Errorf("github: build list PR comments request: %w", err)
	}
	c.setHeaders(req)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("github: list PR review comments: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("github: list PR #%d review comments: unexpected status %d: %s", prNumber, resp.StatusCode, readErrorBody(resp.Body))
	}
	var out []PullRequestReviewComment
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&out); err != nil {
		return nil, fmt.Errorf("github: decode PR review comments: %w", err)
	}
	return out, nil
}

func (c *Client) url(format string, args ...any) string {
	return c.BaseURL + fmt.Sprintf(format, args...)
}

func (c *Client) setHeaders(req *http.Request) {
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", APIVersion)
	req.Header.Set("User-Agent", "cadence")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
}

func readErrorBody(r io.Reader) string {
	b, _ := io.ReadAll(io.LimitReader(r, 4<<10))
	return strings.TrimSpace(string(b))
}
