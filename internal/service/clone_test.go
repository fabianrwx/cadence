package service

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/fabianrwx/cadence/internal/store"
	"github.com/fabianrwx/cadence/internal/vcs"
)

type testGitRemote struct {
	server   *httptest.Server
	bareDir  string
	workDir  string
	repoURL  string
	branch   string
	headSHA  string
}

func newTestGitRemote(t *testing.T, branch, requiredUser, requiredPass string) *testGitRemote {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	serveRoot := filepath.Join(root, "srv")
	bareDir := filepath.Join(serveRoot, "demo.git")
	workDir := filepath.Join(root, "work")

	if err := os.MkdirAll(bareDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := vcs.RunGit(ctx, bareDir, "init", "--bare", "--initial-branch="+branch); err != nil {
		t.Fatalf("git init --bare: %v", err)
	}
	if _, err := vcs.RunGit(ctx, workDir, "init", "--initial-branch="+branch); err != nil {
		t.Fatalf("git init work: %v", err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "README.md"), []byte("# Demo Repo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := vcs.RunGit(ctx, workDir, "add", "README.md"); err != nil {
		t.Fatal(err)
	}
	if _, err := vcs.RunGit(ctx, workDir, "commit", "-m", "initial commit"); err != nil {
		t.Fatal(err)
	}
	if _, err := vcs.RunGit(ctx, workDir, "remote", "add", "origin", bareDir); err != nil {
		t.Fatal(err)
	}
	if _, err := vcs.RunGit(ctx, workDir, "push", "-u", "origin", branch); err != nil {
		t.Fatal(err)
	}
	if _, err := vcs.RunGit(ctx, bareDir, "update-server-info"); err != nil {
		t.Fatal(err)
	}
	headSHA, err := vcs.HeadSHA(ctx, workDir)
	if err != nil {
		t.Fatal(err)
	}

	fs := http.FileServer(http.Dir(serveRoot))
	var expectedAuth string
	if requiredPass != "" {
		expectedAuth = "Basic " + base64.StdEncoding.EncodeToString([]byte(requiredUser+":"+requiredPass))
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if expectedAuth != "" && r.Header.Get("Authorization") != expectedAuth {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		fs.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)

	return &testGitRemote{
		server:  srv,
		bareDir: bareDir,
		workDir: workDir,
		repoURL: srv.URL + "/demo.git",
		branch:  branch,
		headSHA: headSHA,
	}
}

func (r *testGitRemote) commitAndPush(t *testing.T, filename, content, msg string) string {
	t.Helper()
	ctx := context.Background()
	if err := os.WriteFile(filepath.Join(r.workDir, filename), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := vcs.RunGit(ctx, r.workDir, "add", filename); err != nil {
		t.Fatal(err)
	}
	if _, err := vcs.RunGit(ctx, r.workDir, "commit", "-m", msg); err != nil {
		t.Fatal(err)
	}
	if _, err := vcs.RunGit(ctx, r.workDir, "push", "origin", r.branch); err != nil {
		t.Fatal(err)
	}
	if _, err := vcs.RunGit(ctx, r.bareDir, "update-server-info"); err != nil {
		t.Fatal(err)
	}
	sha, err := vcs.HeadSHA(ctx, r.workDir)
	if err != nil {
		t.Fatal(err)
	}
	r.headSHA = sha
	return sha
}

func TestCreateProjectClonePublicAndSync(t *testing.T) {
	t.Setenv("CADENCE_ALLOW_INSECURE_HOSTS", "true")
	ctx := context.Background()
	svc := newTestService(t)
	reposDir := filepath.Join(t.TempDir(), "managed-repos")
	svc.SetReposDir(reposDir)

	remote := newTestGitRemote(t, "develop", "", "")

	proj, err := svc.CreateProject(ctx, CreateProjectInput{
		Key:               "CLN",
		Name:              "Cloned Repo",
		RepoURL:           remote.repoURL,
		CloneRepo:         true,
		SeedStarterAgents: true,
	})
	if err != nil {
		t.Fatalf("CreateProject clone failed: %v", err)
	}

	wantRoot := filepath.Join(reposDir, "cln")
	if proj.RootDir != wantRoot {
		t.Fatalf("expected managed root_dir %q, got %q", wantRoot, proj.RootDir)
	}
	if proj.DefaultBranch != "develop" {
		t.Fatalf("expected auto-detected default branch 'develop', got %q", proj.DefaultBranch)
	}
	if len(proj.AllowedHosts) != 1 || proj.AllowedHosts[0] != strings.ToLower(remote.server.URL) {
		t.Fatalf("expected auto-derived allowed_hosts [%s], got %+v", remote.server.URL, proj.AllowedHosts)
	}
	if _, err := os.Stat(filepath.Join(proj.RootDir, "README.md")); err != nil {
		t.Fatalf("expected README.md in cloned repo: %v", err)
	}

	// Audit event recorded for clone.
	audits, err := svc.Store().ListAuditEvents(ctx, proj.ID, 10)
	if err != nil || len(audits) != 1 || audits[0].Action != "git_repo_clone" || audits[0].Result != "allowed" {
		t.Fatalf("expected git_repo_clone audit event, got %+v err=%v", audits, err)
	}

	// Duplicate key must fail fast with ErrConflict before touching disk.
	if _, err := svc.CreateProject(ctx, CreateProjectInput{
		Key:       "CLN",
		Name:      "Duplicate",
		RepoURL:   remote.repoURL,
		CloneRepo: true,
	}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("expected ErrConflict for duplicate key, got %v", err)
	}

	// Push new commit to remote and sync.
	newSHA := remote.commitAndPush(t, "hello.txt", "world\n", "add hello")
	syncRes, err := svc.SyncProjectRepo(ctx, proj.Key, "local")
	if err != nil {
		t.Fatalf("SyncProjectRepo failed: %v", err)
	}
	if !syncRes.FastForwarded || syncRes.HeadSHA != newSHA || syncRes.Branch != "develop" {
		t.Fatalf("unexpected sync result: %+v (want fast-forward to %s)", syncRes, newSHA)
	}
	if _, err := os.Stat(filepath.Join(proj.RootDir, "hello.txt")); err != nil {
		t.Fatalf("expected hello.txt after fast-forward sync: %v", err)
	}

	// Second sync is a clean no-op.
	syncRes2, err := svc.SyncProjectRepo(ctx, proj.Key, "local")
	if err != nil {
		t.Fatalf("second SyncProjectRepo failed: %v", err)
	}
	if syncRes2.FastForwarded || syncRes2.HeadSHA != newSHA {
		t.Fatalf("expected no-op second sync, got %+v", syncRes2)
	}
}

func TestCreateProjectClonePrivateAuthAndCleanupOnFailure(t *testing.T) {
	t.Setenv("CADENCE_ALLOW_INSECURE_HOSTS", "true")
	ctx := context.Background()
	svc := newTestService(t)
	reposDir := filepath.Join(t.TempDir(), "managed-repos")
	svc.SetReposDir(reposDir)

	const secretToken = "ghp_super_secret_pat_999"
	remote := newTestGitRemote(t, "main", "x-access-token", secretToken)

	// Wrong password fails with ErrGitOperation, redacts secret, and removes partial target dir.
	badToken := "ghp_wrong_secret_777"
	_, err := svc.CreateProject(ctx, CreateProjectInput{
		Key:       "PRIV",
		Name:      "Private App",
		RepoURL:   remote.repoURL,
		CloneRepo: true,
		GitToken:  badToken,
	})
	if !errors.Is(err, ErrGitOperation) {
		t.Fatalf("expected ErrGitOperation on bad credentials, got %v", err)
	}
	if strings.Contains(err.Error(), badToken) {
		t.Fatalf("error leaked secret token: %s", err.Error())
	}
	if _, statErr := os.Stat(filepath.Join(reposDir, "priv")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected failed clone directory to be cleaned up, stat err=%v", statErr)
	}

	// Correct PAT succeeds and stores encrypted credential.
	proj, err := svc.CreateProject(ctx, CreateProjectInput{
		Key:       "PRIV",
		Name:      "Private App",
		RepoURL:   remote.repoURL,
		CloneRepo: true,
		GitToken:  secretToken,
	})
	if err != nil {
		t.Fatalf("expected private clone to succeed, got %v", err)
	}
	if !proj.HasGitCredential {
		t.Fatalf("expected HasGitCredential=true on cloned private project")
	}

	// Sync uses decrypted stored PAT cleanly.
	newSHA := remote.commitAndPush(t, "priv.txt", "ok\n", "private update")
	res, err := svc.SyncProjectRepo(ctx, proj.Key, "local")
	if err != nil || !res.FastForwarded || res.HeadSHA != newSHA {
		t.Fatalf("private sync failed: res=%+v err=%v", res, err)
	}
}

func TestCreateProjectCloneTeamModeRestrictsPaths(t *testing.T) {
	t.Setenv("CADENCE_ALLOW_INSECURE_HOSTS", "true")
	ctx := context.Background()
	svc := newTestService(t)
	reposDir := filepath.Join(t.TempDir(), "managed")
	svc.SetReposDir(reposDir)
	svc.SetManagedReposOnly(true)

	remote := newTestGitRemote(t, "main", "", "")

	// Escape via absolute path outside reposDir must be forbidden.
	outside := filepath.Join(t.TempDir(), "escape")
	if _, err := svc.CreateProject(ctx, CreateProjectInput{
		Key:       "ESC",
		Name:      "Escape",
		RepoURL:   remote.repoURL,
		RootDir:   outside,
		CloneRepo: true,
	}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for outside path in team mode, got %v", err)
	}

	// Escape via relative traversal must be forbidden.
	traversal := filepath.Join(reposDir, "..", "pwned")
	if _, err := svc.CreateProject(ctx, CreateProjectInput{
		Key:       "TRV",
		Name:      "Traversal",
		RepoURL:   remote.repoURL,
		RootDir:   traversal,
		CloneRepo: true,
	}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for traversal path in team mode, got %v", err)
	}
}

func TestCreateProjectCloneConcurrencyRaceSafe(t *testing.T) {
	t.Setenv("CADENCE_ALLOW_INSECURE_HOSTS", "true")
	ctx := context.Background()
	svc := newTestService(t)
	reposDir := filepath.Join(t.TempDir(), "managed")
	svc.SetReposDir(reposDir)

	remote := newTestGitRemote(t, "main", "", "")

	var wg sync.WaitGroup
	var mu sync.Mutex
	successes := 0
	failures := 0

	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := svc.CreateProject(ctx, CreateProjectInput{
				Key:       "RACE",
				Name:      "Race Clone",
				RepoURL:   remote.repoURL,
				CloneRepo: true,
			})
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				successes++
			} else {
				failures++
			}
		}()
	}
	wg.Wait()

	if successes != 1 || failures != 3 {
		t.Fatalf("expected exactly 1 winner and 3 failures in concurrent clone race, got successes=%d failures=%d", successes, failures)
	}
	if _, err := os.Stat(filepath.Join(reposDir, "race", "README.md")); err != nil {
		t.Fatalf("winning cloned repository was damaged or deleted by losing racer: %v", err)
	}
}
