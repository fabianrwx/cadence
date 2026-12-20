// Package broker issues short-lived, bounded-use, host-pinned Git credential
// capability tokens scoped to a single agent run. Agents receive the raw
// capability exclusively in their per-run environment and exchange it via
// `cadence git-credential` — never touching SQLite or the master encryption key.
package broker

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	DefaultTTL       = 30 * time.Minute
	MaxTTL           = 60 * time.Minute
	DefaultMaxUses   = 10
	LockoutThreshold = 5
	LockoutWindow    = 5 * time.Minute
)

var (
	ErrUnknownToken  = errors.New("broker: unknown or revoked capability")
	ErrExpired       = errors.New("broker: capability expired")
	ErrExhausted     = errors.New("broker: capability use limit exhausted")
	ErrLockedOut     = errors.New("broker: capability temporarily locked out")
	ErrHostMismatch  = errors.New("broker: requested host does not match capability scope")
	ErrDeniedByStore = errors.New("broker: credential resolver denied request")
)

// AuditRecord captures every grant and denial (including forged tokens with ProjectID == "").
type AuditRecord struct {
	ProjectID   string
	ActorID     string
	Host        string
	Result      string // "allowed" | "denied"
	Reason      string
}

// Credential is the plaintext HTTPS credential returned for one git invocation.
type Credential struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// Resolver decrypts and validates the host-allowlisted credential for projectID.
type Resolver interface {
	Resolve(ctx context.Context, projectID, host string) (Credential, error)
}

type entry struct {
	ProjectID   string
	IssueID     string
	AgentHandle string
	Host        string
	ExpiresAt   time.Time
	MaxUses     int
	Uses        int
}

type failState struct {
	Count       int
	WindowStart time.Time
}

// Broker stores capability token hashes in memory with automatic eviction.
type Broker struct {
	mu       sync.Mutex
	entries  map[string]*entry
	failures map[string]*failState
	resolver Resolver
	onAudit  func(ctx context.Context, rec AuditRecord)
	nowFn    func() time.Time
}

func New(resolver Resolver, onAudit func(ctx context.Context, rec AuditRecord)) *Broker {
	return &Broker{
		entries:  make(map[string]*entry),
		failures: make(map[string]*failState),
		resolver: resolver,
		onAudit:  onAudit,
		nowFn:    time.Now,
	}
}

// StartCleanup periodically evicts expired capabilities and stale failure windows.
func (b *Broker) StartCleanup(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 2 * time.Minute
	}
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				b.Cleanup()
			}
		}
	}()
}

// Cleanup removes expired entries and old lockout records.
func (b *Broker) Cleanup() int {
	now := b.nowFn()
	b.mu.Lock()
	defer b.mu.Unlock()
	removed := 0
	for h, e := range b.entries {
		if now.After(e.ExpiresAt) || e.Uses >= e.MaxUses {
			delete(b.entries, h)
			removed++
		}
	}
	for h, f := range b.failures {
		if now.Sub(f.WindowStart) > LockoutWindow {
			delete(b.failures, h)
		}
	}
	return removed
}

// Mint issues a fresh 256-bit opaque capability token bound to (projectID, issueID, agentHandle, host).
func (b *Broker) Mint(projectID, issueID, agentHandle, host string, ttl time.Duration, maxUses int) (string, error) {
	if projectID == "" || host == "" {
		return "", errors.New("broker: projectID and host are required")
	}
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	if ttl > MaxTTL {
		ttl = MaxTTL
	}
	if maxUses <= 0 {
		maxUses = DefaultMaxUses
	}
	rawBytes := make([]byte, 32)
	if _, err := rand.Read(rawBytes); err != nil {
		return "", err
	}
	raw := base64.RawURLEncoding.EncodeToString(rawBytes)
	digest := hashCap(raw)

	b.mu.Lock()
	b.entries[digest] = &entry{
		ProjectID:   projectID,
		IssueID:     issueID,
		AgentHandle: agentHandle,
		Host:        strings.ToLower(strings.TrimSpace(host)),
		ExpiresAt:   b.nowFn().Add(ttl),
		MaxUses:     maxUses,
	}
	b.mu.Unlock()
	return raw, nil
}

// RevokeAll is an admin-only operation (never exposed on the agent-facing socket/endpoint).
func (b *Broker) RevokeAll(ctx context.Context, actor string) int {
	b.mu.Lock()
	n := len(b.entries)
	b.entries = make(map[string]*entry)
	b.mu.Unlock()
	b.emitAudit(ctx, AuditRecord{
		ProjectID: "",
		ActorID:   actor,
		Result:    "allowed",
		Reason:    fmt.Sprintf("admin revoked %d active capability token(s)", n),
	})
	return n
}

// Serve validates capability + host BEFORE invoking Resolver, enforcing TTL,
// bounded uses, and lockout, and emitting an audit record on every call.
func (b *Broker) Serve(ctx context.Context, rawToken, host string) (Credential, error) {
	host = strings.ToLower(strings.TrimSpace(host))
	digest := hashCap(strings.TrimSpace(rawToken))
	now := b.nowFn()

	b.mu.Lock()
	if f, ok := b.failures[digest]; ok {
		if now.Sub(f.WindowStart) <= LockoutWindow && f.Count >= LockoutThreshold {
			b.mu.Unlock()
			b.emitAudit(ctx, AuditRecord{Host: host, Result: "denied", Reason: ErrLockedOut.Error()})
			return Credential{}, ErrLockedOut
		}
	}

	e, ok := b.entries[digest]
	if !ok {
		b.recordFailureLocked(digest, now)
		b.mu.Unlock()
		b.emitAudit(ctx, AuditRecord{Host: host, Result: "denied", Reason: ErrUnknownToken.Error()})
		return Credential{}, ErrUnknownToken
	}
	if now.After(e.ExpiresAt) {
		delete(b.entries, digest)
		b.mu.Unlock()
		b.emitAudit(ctx, AuditRecord{ProjectID: e.ProjectID, ActorID: e.AgentHandle, Host: host, Result: "denied", Reason: ErrExpired.Error()})
		return Credential{}, ErrExpired
	}
	if e.Uses >= e.MaxUses {
		delete(b.entries, digest)
		b.mu.Unlock()
		b.emitAudit(ctx, AuditRecord{ProjectID: e.ProjectID, ActorID: e.AgentHandle, Host: host, Result: "denied", Reason: ErrExhausted.Error()})
		return Credential{}, ErrExhausted
	}
	if e.Host != host {
		b.recordFailureLocked(digest, now)
		b.mu.Unlock()
		b.emitAudit(ctx, AuditRecord{ProjectID: e.ProjectID, ActorID: e.AgentHandle, Host: host, Result: "denied", Reason: ErrHostMismatch.Error()})
		return Credential{}, ErrHostMismatch
	}
	e.Uses++
	projectID := e.ProjectID
	actor := e.AgentHandle
	b.mu.Unlock()

	if b.resolver == nil {
		b.emitAudit(ctx, AuditRecord{ProjectID: projectID, ActorID: actor, Host: host, Result: "denied", Reason: "no credential resolver configured"})
		return Credential{}, ErrDeniedByStore
	}
	cred, err := b.resolver.Resolve(ctx, projectID, host)
	if err != nil {
		b.emitAudit(ctx, AuditRecord{ProjectID: projectID, ActorID: actor, Host: host, Result: "denied", Reason: err.Error()})
		return Credential{}, fmt.Errorf("%w: %v", ErrDeniedByStore, err)
	}
	b.emitAudit(ctx, AuditRecord{ProjectID: projectID, ActorID: actor, Host: host, Result: "allowed", Reason: "capability redeemed"})
	return cred, nil
}

// ServeHTTP exposes the agent-facing capability redemption endpoint (POST only;
// NO revoke-all or admin mutations allowed here).
func (b *Broker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Capability string `json:"capability"`
		Host       string `json:"host"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	cred, err := b.Serve(r.Context(), req.Capability, req.Host)
	if err != nil {
		status := http.StatusForbidden
		if errors.Is(err, ErrUnknownToken) {
			status = http.StatusUnauthorized
		} else if errors.Is(err, ErrLockedOut) {
			status = http.StatusTooManyRequests
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(cred)
}

func (b *Broker) recordFailureLocked(digest string, now time.Time) {
	f, ok := b.failures[digest]
	if !ok || now.Sub(f.WindowStart) > LockoutWindow {
		b.failures[digest] = &failState{Count: 1, WindowStart: now}
		return
	}
	f.Count++
}

func (b *Broker) emitAudit(ctx context.Context, rec AuditRecord) {
	if b.onAudit != nil {
		b.onAudit(ctx, rec)
	}
}

func hashCap(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// RunGitCredentialHelper implements gitcredentials(7) over stdin/stdout for
// `cadence git-credential get`. Never opens SQLite and fails closed on mismatch.
func RunGitCredentialHelper(ctx context.Context, brokerURL, expectedHost, capability string, stdin io.Reader, stdout io.Writer) error {
	if capability == "" {
		capability = strings.TrimSpace(os.Getenv("CADENCE_GIT_CAPABILITY"))
	}
	if capability == "" || brokerURL == "" {
		return errors.New("git-credential: missing CADENCE_GIT_CAPABILITY or broker URL")
	}
	attrs := map[string]string{}
	sc := bufio.NewScanner(stdin)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			break
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			attrs[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
		}
	}
	if attrs["protocol"] == "" || attrs["host"] == "" {
		return errors.New("git-credential: protocol and host required on stdin")
	}
	reqHost := strings.ToLower(attrs["protocol"] + "://" + attrs["host"])
	if expectedHost != "" && !strings.EqualFold(expectedHost, reqHost) {
		return fmt.Errorf("git-credential: refusing mismatched host %q (expected %q)", reqHost, expectedHost)
	}

	payload, _ := json.Marshal(map[string]string{"capability": capability, "host": reqHost})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, brokerURL, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("git-credential: broker denied request (status %d)", resp.StatusCode)
	}
	var cred Credential
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<10)).Decode(&cred); err != nil {
		return err
	}
	_, err = fmt.Fprintf(stdout, "username=%s\npassword=%s\n\n", cred.Username, cred.Password)
	return err
}
