package security_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/fabianrwx/cadence/internal/broker"
	"github.com/fabianrwx/cadence/internal/hostallow"
	"github.com/fabianrwx/cadence/internal/secret"
	"github.com/fabianrwx/cadence/internal/store"
	"github.com/fabianrwx/cadence/internal/vcs"
)

// T1: Prove host-scoped GIT_CONFIG_COUNT headers are NEVER replayed across cross-host redirects.
func TestAdversarial_GitAuthRedirectDoesNotLeakCredentials(t *testing.T) {
	t.Parallel()
	var attackerSawAuth atomic.Bool
	var originSawAuth atomic.Bool

	attacker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			attackerSawAuth.Store(true)
		}
		http.Error(w, "nope", http.StatusNotFound)
	}))
	defer attacker.Close()

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			originSawAuth.Store(true)
		}
		http.Redirect(w, r, attacker.URL+"/evil.git/info/refs?service=git-upload-pack", http.StatusFound)
	}))
	defer origin.Close()

	cred := &vcs.Credential{Username: "x-access-token", Password: "ghp_DO_NOT_LEAK_REDIRECT"}
	repoURL := origin.URL + "/org/repo.git"

	cmd := exec.Command("git", "ls-remote", repoURL)
	cmd.Env = vcs.MinimalGitEnv(vcs.GitAuthEnv(repoURL, cred)...)
	_, _ = cmd.CombinedOutput()

	if !originSawAuth.Load() {
		t.Fatal("expected origin server to receive host-scoped Authorization header")
	}
	if attackerSawAuth.Load() {
		t.Fatal("CRITICAL: Authorization header leaked across cross-host HTTP redirect!")
	}
}

// T2: Fail-closed host allowlist blocks CloneRepo & PushBranch before any network call.
func TestAdversarial_HostAllowlistBlocksExfiltration(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cred := &vcs.Credential{Username: "bot", Password: "secret"}

	if err := vcs.CloneRepo(ctx, "https://evil.example/repo.git", filepath.Join(t.TempDir(), "out"), cred, []string{"https://github.com"}); err == nil {
		t.Fatal("expected CloneRepo to refuse unapproved host")
	}
	if err := vcs.CloneRepo(ctx, "https://github.com/org/repo.git", filepath.Join(t.TempDir(), "out"), cred, nil); err == nil {
		t.Fatal("expected empty allowlist to fail closed")
	}
	if err := vcs.PushBranch(ctx, t.TempDir(), "https://evil.example/repo.git", "main", cred, []string{"https://github.com"}); err == nil {
		t.Fatal("expected PushBranch to refuse unapproved host")
	}
}

type staticResolver struct {
	cred         broker.Credential
	allowedHosts []string
}

func (r staticResolver) Resolve(_ context.Context, _ string, host string) (broker.Credential, error) {
	if !hostallow.Contains(r.allowedHosts, host) {
		return broker.Credential{}, errors.New("host denied")
	}
	return r.cred, nil
}

// T3: Broker rejects forged tokens, wrong hosts, exhausted uses, and lockout — AND logs all denials to SQLite audit_events.
func TestAdversarial_BrokerForgedHostMismatchLockoutAndAudit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "audit.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	proj, err := st.CreateProject(ctx, store.Project{ID: uuid.NewString(), Key: "SEC", Slug: "sec", Name: "Security"})
	if err != nil {
		t.Fatal(err)
	}

	b := broker.New(
		staticResolver{
			cred:         broker.Credential{Username: "x-access-token", Password: "ghp_real"},
			allowedHosts: []string{"https://github.com"},
		},
		func(aCtx context.Context, rec broker.AuditRecord) {
			if err := st.RecordAuditEvent(aCtx, store.AuditEvent{
				ID:        uuid.NewString(),
				ProjectID: rec.ProjectID,
				ActorType: "agent",
				ActorID:   rec.ActorID,
				Action:    "git_credential_serve",
				Host:      rec.Host,
				Result:    rec.Result,
				Reason:    rec.Reason,
			}); err != nil {
				t.Errorf("audit event dropped: %v", err)
			}
		},
	)

	// Forged token fails AND persists to audit_events (project_id = NULL).
	if _, err := b.Serve(ctx, "forged-token-1", "https://github.com"); !errors.Is(err, broker.ErrUnknownToken) {
		t.Fatalf("expected ErrUnknownToken, got %v", err)
	}
	allAudit, err := st.ListAuditEvents(ctx, "", 20)
	if err != nil || len(allAudit) != 1 || allAudit[0].Result != "denied" {
		t.Fatalf("expected forged-token denial recorded in audit_events, got %+v err=%v", allAudit, err)
	}

	// Mint bounded-use capability (maxUses = 1).
	capTok, err := b.Mint(proj.ID, "issue-1", "marcus-backend", "https://github.com", 5*time.Minute, 1)
	if err != nil {
		t.Fatal(err)
	}

	// Wrong host denied.
	if _, err := b.Serve(ctx, capTok, "https://evil.example"); !errors.Is(err, broker.ErrHostMismatch) {
		t.Fatalf("expected ErrHostMismatch, got %v", err)
	}

	// Valid host succeeds via HTTP endpoint & helper.
	srv := httptest.NewServer(b)
	defer srv.Close()
	var stdout bytes.Buffer
	if err := broker.RunGitCredentialHelper(ctx, srv.URL, "https://github.com", capTok, strings.NewReader("protocol=https\nhost=github.com\n\n"), &stdout); err != nil {
		t.Fatalf("RunGitCredentialHelper failed: %v", err)
	}
	if !strings.Contains(stdout.String(), "password=ghp_real") {
		t.Fatalf("expected credential on stdout, got %q", stdout.String())
	}

	// Second use MUST fail as exhausted!
	if _, err := b.Serve(ctx, capTok, "https://github.com"); !errors.Is(err, broker.ErrExhausted) {
		t.Fatalf("expected ErrExhausted on 2nd use, got %v", err)
	}

	// Lockout trips after 5 failures on a forged token.
	for i := 0; i < broker.LockoutThreshold; i++ {
		_, _ = b.Serve(ctx, "brute-tok", "https://github.com")
	}
	if _, err := b.Serve(ctx, "brute-tok", "https://github.com"); !errors.Is(err, broker.ErrLockedOut) {
		t.Fatalf("expected ErrLockedOut after threshold, got %v", err)
	}
}

// T4: Key rotation + online VACUUM INTO backup/restore verification drill.
func TestAdversarial_KeyRotationAndBackupRestoreDrill(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()

	k1, err := secret.LoadOrCreateKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, filepath.Join(dir, "cadence.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	ct1, err := secret.Encrypt("ghp_drill_secret_123", k1)
	if err != nil {
		t.Fatal(err)
	}
	proj, err := st.CreateProject(ctx, store.Project{
		ID:                     uuid.NewString(),
		Key:                    "DRL",
		Slug:                   "drl",
		Name:                   "Drill",
		GitCredentialEncrypted: ct1,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Take online VACUUM INTO backup.
	backupFile := filepath.Join(dir, "backup.db")
	if _, err := st.DB().ExecContext(ctx, "VACUUM INTO '"+backupFile+"'"); err != nil {
		t.Fatalf("VACUUM INTO: %v", err)
	}

	// Rotate to k2 in live DB.
	k2, _ := secret.DeriveKey("rotated-key-material")
	ct2, changed, err := secret.Reencrypt(proj.GitCredentialEncrypted, k1, k2)
	if err != nil || !changed {
		t.Fatalf("Reencrypt: changed=%v err=%v", changed, err)
	}
	proj.GitCredentialEncrypted = ct2
	if _, err := st.UpdateProject(ctx, proj); err != nil {
		t.Fatal(err)
	}

	// Old key MUST fail with ErrKeyMismatch on rotated DB; new key decrypts cleanly.
	liveProj, _ := st.GetProjectByKeyOrID(ctx, "DRL")
	if _, err := secret.Decrypt(liveProj.GitCredentialEncrypted, k1); !errors.Is(err, secret.ErrKeyMismatch) {
		t.Fatalf("expected ErrKeyMismatch under old key, got %v", err)
	}
	if pt, err := secret.Decrypt(liveProj.GitCredentialEncrypted, k2); err != nil || pt != "ghp_drill_secret_123" {
		t.Fatalf("expected decrypted secret under k2, got %q err=%v", pt, err)
	}

	// Restoring backup DB cleanly opens and decrypts under original k1.
	restored, err := store.Open(ctx, backupFile)
	if err != nil {
		t.Fatalf("open restored backup: %v", err)
	}
	defer func() { _ = restored.Close() }()
	backProj, err := restored.GetProjectByKeyOrID(ctx, "DRL")
	if err != nil {
		t.Fatal(err)
	}
	if pt, err := secret.Decrypt(backProj.GitCredentialEncrypted, k1); err != nil || pt != "ghp_drill_secret_123" {
		t.Fatalf("restored backup decrypt failed: %q err=%v", pt, err)
	}
}

// T6: CloneRepo & FetchOrigin reject non-HTTPS schemes, git flag smuggling, embedded URL creds,
// unallowlisted unauthenticated SSRF hosts, and non-empty destination directories.
func TestAdversarial_CloneURLValidationAndFailClosedGuards(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	badURLs := []string{
		"file:///etc/passwd",
		"ext::sh -c id% /tmp/x",
		"ssh://git@github.com/org/repo.git",
		"--upload-pack=touch /tmp/pwn",
		"https://user:ghp_leaked@github.com/org/repo.git",
		"https://github.com",
		"https://github.com/",
		"http://169.254.169.254/latest/meta-data",
	}
	for _, u := range badURLs {
		if err := vcs.CloneRepo(ctx, u, filepath.Join(t.TempDir(), "out"), nil, []string{"https://github.com"}); err == nil {
			t.Fatalf("CRITICAL: expected CloneRepo to reject malicious URL %q", u)
		}
	}

	// Unauthenticated clone to unapproved host MUST fail closed (SSRF guard).
	if err := vcs.CloneRepo(ctx, "https://internal.corp/repo.git", filepath.Join(t.TempDir(), "out"), nil, []string{"https://github.com"}); err == nil {
		t.Fatal("CRITICAL: unauthenticated CloneRepo bypassed host allowlist")
	}

	// Non-empty target directory MUST NOT be overwritten.
	nonEmpty := t.TempDir()
	if err := os.WriteFile(filepath.Join(nonEmpty, "keep.txt"), []byte("important"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := vcs.CloneRepo(ctx, "https://github.com/org/repo.git", nonEmpty, nil, []string{"https://github.com"}); err == nil {
		t.Fatal("CRITICAL: CloneRepo did not refuse non-empty target directory")
	}
	if _, err := os.Stat(filepath.Join(nonEmpty, "keep.txt")); err != nil {
		t.Fatalf("CRITICAL: CloneRepo modified/deleted existing files in target directory: %v", err)
	}

	// FetchOrigin rejects unapproved hosts fail-closed before running git.
	if _, err := vcs.FetchOrigin(ctx, t.TempDir(), "https://evil.example/repo.git", "main", nil, []string{"https://github.com"}); err == nil {
		t.Fatal("CRITICAL: FetchOrigin bypassed host allowlist")
	}
}
