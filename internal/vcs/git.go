// Package vcs provides safe Git worktree management, dedicated integration
// worktree operations, host-scoped credential injection, branch integration
// classification, empty-handoff guards, and diff-derived story shape detection.
package vcs

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/fabianrwx/cadence/internal/hostallow"
)

// ErrDetachedHEAD is returned by CurrentBranch when HEAD does not point at a
// named branch (fixing Shepherd v1's bug of returning "main" on detached HEAD).
var ErrDetachedHEAD = errors.New("vcs: repository is on a detached HEAD")

// Credential is an HTTPS git credential whose String/GoString redact the password.
type Credential struct {
	Username string
	Password string
}

func (c Credential) IsZero() bool { return c.Username == "" && c.Password == "" }
func (c Credential) String() string {
	return "vcs.Credential{username:" + c.Username + ", password:***}"
}
func (c Credential) GoString() string { return c.String() }

func (c Credential) authHeaderValue() string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(c.Username+":"+c.Password))
}

// GitAuthEnv returns host-scoped GIT_CONFIG_COUNT env vars so HTTPS credentials
// are never passed in argv, never persisted to .git/config, and never replayed
// across cross-host HTTP redirects.
func GitAuthEnv(repoURL string, cred *Credential) []string {
	if cred == nil || cred.IsZero() {
		return nil
	}
	key := "http.extraHeader"
	if u, err := url.Parse(repoURL); err == nil && u.Scheme != "" && u.Host != "" {
		key = "http." + strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host) + "/.extraHeader"
	}
	return []string{
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=" + key,
		"GIT_CONFIG_VALUE_0=Authorization: " + cred.authHeaderValue(),
	}
}

// MinimalGitEnv returns a scrubbed environment for git subprocesses so daemon
// secrets (LLM keys, CADENCE_CREDENTIAL_KEY) and ambient ~/.gitconfig helpers
// never leak into or intercept git commands.
func MinimalGitEnv(extra ...string) []string {
	env := []string{
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_SYSTEM=" + os.DevNull,
		"GIT_CONFIG_GLOBAL=" + os.DevNull,
	}
	if path := os.Getenv("PATH"); path != "" {
		env = append(env, "PATH="+path)
	}
	if home := os.Getenv("HOME"); home != "" {
		env = append(env, "HOME="+home)
	}
	return append(env, extra...)
}

// RunGit runs a git command in dir with deterministic author identity and scrubbed env.
func RunGit(ctx context.Context, dir string, args ...string) (string, error) {
	fullArgs := append([]string{"-c", "user.name=Cadence", "-c", "user.email=cadence@local"}, args...)
	cmd := exec.CommandContext(ctx, "git", fullArgs...)
	cmd.Dir = dir
	cmd.Env = MinimalGitEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		return strings.TrimSpace(string(out)), fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

// CurrentBranch returns the active branch name in dir. Unlike Shepherd v1,
// detached HEAD explicitly returns ErrDetachedHEAD instead of lying "main".
func CurrentBranch(ctx context.Context, dir string) (string, error) {
	out, err := RunGit(ctx, dir, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		// Verify whether HEAD exists as a detached commit vs invalid repo.
		if _, revErr := RunGit(ctx, dir, "rev-parse", "--verify", "HEAD"); revErr == nil {
			return "", ErrDetachedHEAD
		}
		return "", err
	}
	out = strings.TrimSpace(out)
	if out == "" {
		return "", ErrDetachedHEAD
	}
	return out, nil
}

// HeadSHA returns the commit hash at HEAD in dir.
func HeadSHA(ctx context.Context, dir string) (string, error) {
	out, err := RunGit(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return "", fmt.Errorf("vcs: rev-parse HEAD in %s: %w", dir, err)
	}
	return strings.TrimSpace(out), nil
}

// HasTrackedChanges reports whether dir has staged or unstaged changes to tracked files.
func HasTrackedChanges(ctx context.Context, dir string) (bool, error) {
	out, err := RunGit(ctx, dir, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return false, fmt.Errorf("vcs: git status in %s: %w", dir, err)
	}
	return strings.TrimSpace(out) != "", nil
}

// BranchIsMerged reports whether branch is an ancestor of target.
func BranchIsMerged(ctx context.Context, repoDir, branch, target string) bool {
	_, err := RunGit(ctx, repoDir, "merge-base", "--is-ancestor", branch, target)
	return err == nil
}

// BranchAheadBehind returns how many commits branch is ahead and behind target.
func BranchAheadBehind(ctx context.Context, repoDir, branch, target string) (ahead, behind int, err error) {
	out, err := RunGit(ctx, repoDir, "rev-list", "--left-right", "--count", target+"..."+branch)
	if err != nil {
		return 0, 0, err
	}
	fields := strings.Fields(out)
	if len(fields) != 2 {
		return 0, 0, fmt.Errorf("vcs: unexpected rev-list count output %q", out)
	}
	behind, err = strconv.Atoi(fields[0])
	if err != nil {
		return 0, 0, err
	}
	ahead, err = strconv.Atoi(fields[1])
	if err != nil {
		return 0, 0, err
	}
	return ahead, behind, nil
}

// EnsureLocalExclude adds pattern to .git/info/exclude without modifying committed .gitignore.
func EnsureLocalExclude(ctx context.Context, repoDir, pattern string) error {
	gitCommonDir, err := RunGit(ctx, repoDir, "rev-parse", "--git-common-dir")
	if err != nil {
		return err
	}
	if !filepath.IsAbs(gitCommonDir) {
		gitCommonDir = filepath.Join(repoDir, gitCommonDir)
	}
	excludePath := filepath.Join(gitCommonDir, "info", "exclude")
	if err := os.MkdirAll(filepath.Dir(excludePath), 0o755); err != nil {
		return err
	}
	existing, _ := os.ReadFile(excludePath)
	for _, line := range strings.Split(string(existing), "\n") {
		if strings.TrimSpace(line) == pattern {
			return nil
		}
	}
	f, err := os.OpenFile(excludePath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	prefix := ""
	if len(existing) > 0 && !strings.HasSuffix(string(existing), "\n") {
		prefix = "\n"
	}
	_, err = f.WriteString(prefix + pattern + "\n")
	return err
}

// ValidateCloneURL validates that repoURL is a safe HTTP(S) Git remote URL
// without git flag smuggling, unsupported schemes (file://, ext::, ssh://),
// or embedded credentials. Returns the normalized scheme://host.
func ValidateCloneURL(repoURL string) (string, error) {
	uStr := strings.TrimSpace(repoURL)
	if uStr == "" {
		return "", errors.New("vcs: repository URL is required")
	}
	if strings.HasPrefix(uStr, "-") {
		return "", errors.New("vcs: invalid repository URL")
	}
	u, err := url.Parse(uStr)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("vcs: invalid repository URL %q", uStr)
	}
	if u.User != nil {
		return "", errors.New("vcs: repository URL must not embed credentials; provide username and token separately")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && scheme != "http" {
		return "", fmt.Errorf("vcs: unsupported repository URL scheme %q (only https is allowed)", scheme)
	}
	if strings.Trim(u.Path, "/") == "" {
		return "", fmt.Errorf("vcs: repository URL %q must include a repository path", uStr)
	}
	host := hostallow.HostFromRepoURL(uStr)
	normHost, err := hostallow.Normalize(host)
	if err != nil {
		return "", fmt.Errorf("vcs: %w", err)
	}
	return normHost, nil
}

func allowedGitProtocols() string {
	if hostallow.InsecureEnabled() {
		return "https:http"
	}
	return "https"
}

func runGitNetwork(ctx context.Context, dir, repoURL string, cred *Credential, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	extra := append([]string{"GIT_ALLOW_PROTOCOL=" + allowedGitProtocols()}, GitAuthEnv(repoURL, cred)...)
	cmd.Env = MinimalGitEnv(extra...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process != nil {
			return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		}
		return nil
	}
	cmd.WaitDelay = 3 * time.Second

	out, err := cmd.CombinedOutput()
	msg := string(out)
	if cred != nil && cred.Password != "" {
		msg = strings.ReplaceAll(msg, cred.Password, "***")
	}
	if err != nil {
		return strings.TrimSpace(msg), err
	}
	return strings.TrimSpace(msg), nil
}

// CloneRepo clones repoURL into targetDir using fail-closed host allowlisting,
// protocol restriction (https only by default), Setpgid process cleanup, and
// host-scoped HTTPS auth. Partial clones are cleaned up on failure.
func CloneRepo(ctx context.Context, repoURL, targetDir string, cred *Credential, allowedHosts []string) error {
	repoURL = strings.TrimSpace(repoURL)
	targetDir = strings.TrimSpace(targetDir)
	if repoURL == "" || targetDir == "" {
		return errors.New("vcs: repoURL and targetDir are required")
	}
	if strings.HasPrefix(targetDir, "-") {
		return errors.New("vcs: invalid target directory")
	}
	host, err := ValidateCloneURL(repoURL)
	if err != nil {
		return err
	}
	if !hostallow.Contains(allowedHosts, host) {
		return fmt.Errorf("vcs: refusing to clone %s: host %q is not in project's allowed hosts", repoURL, host)
	}

	if info, statErr := os.Stat(targetDir); statErr == nil {
		if !info.IsDir() {
			return fmt.Errorf("vcs: target path %s already exists and is not a directory", targetDir)
		}
		entries, readErr := os.ReadDir(targetDir)
		if readErr != nil {
			return fmt.Errorf("vcs: read target directory: %w", readErr)
		}
		if len(entries) > 0 {
			return fmt.Errorf("vcs: target directory %s already exists and is not empty", targetDir)
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return fmt.Errorf("vcs: stat target directory: %w", statErr)
	}

	parentDir := filepath.Dir(targetDir)
	if err := os.MkdirAll(parentDir, 0o755); err != nil {
		return fmt.Errorf("vcs: mkdir parent: %w", err)
	}

	// Clone into a private sibling staging directory and atomically rename into
	// targetDir so failed or racing clones can never corrupt or delete a live
	// repository at targetDir.
	stageDir, err := os.MkdirTemp(parentDir, ".cadence-clone-*")
	if err != nil {
		return fmt.Errorf("vcs: create staging directory: %w", err)
	}
	cleanupStage := true
	defer func() {
		if cleanupStage {
			_ = os.RemoveAll(stageDir)
		}
	}()

	out, err := runGitNetwork(ctx, "", repoURL, cred, "clone", "--quiet", "--", repoURL, stageDir)
	if err != nil {
		if out == "" {
			return fmt.Errorf("vcs: git clone failed: %w", err)
		}
		return fmt.Errorf("vcs: git clone failed: %s", out)
	}

	if err := os.Rename(stageDir, targetDir); err != nil {
		return fmt.Errorf("vcs: finalize clone at %s: %w", targetDir, err)
	}
	cleanupStage = false
	return nil
}

// SyncResult describes the state of a repository after syncing with origin.
type SyncResult struct {
	Branch        string `json:"branch"`
	HeadSHA       string `json:"head_sha"`
	FastForwarded bool   `json:"fast_forwarded"`
	SyncedAt      string `json:"synced_at"`
}

// FetchOrigin fetches pruned refs from origin using fail-closed host
// allowlisting and host-scoped HTTPS auth. If the local checkout is clean and
// on targetBranch (or the active branch), it fast-forwards without ever
// rewriting history or mutating dirty files.
func FetchOrigin(ctx context.Context, repoDir, repoURL, targetBranch string, cred *Credential, allowedHosts []string) (SyncResult, error) {
	repoDir = strings.TrimSpace(repoDir)
	repoURL = strings.TrimSpace(repoURL)
	if repoDir == "" || repoURL == "" {
		return SyncResult{}, errors.New("vcs: repoDir and repoURL are required")
	}
	host, err := ValidateCloneURL(repoURL)
	if err != nil {
		return SyncResult{}, err
	}
	if !hostallow.Contains(allowedHosts, host) {
		return SyncResult{}, fmt.Errorf("vcs: refusing to fetch %s: host %q is not in project's allowed hosts", repoURL, host)
	}

	if out, err := runGitNetwork(ctx, repoDir, repoURL, cred, "fetch", "--prune", "--", repoURL, "+refs/heads/*:refs/remotes/origin/*"); err != nil {
		if out == "" {
			return SyncResult{}, fmt.Errorf("vcs: git fetch failed: %w", err)
		}
		return SyncResult{}, fmt.Errorf("vcs: git fetch failed: %s", out)
	}

	branch, branchErr := CurrentBranch(ctx, repoDir)
	beforeSHA, _ := HeadSHA(ctx, repoDir)
	fastForwarded := false

	if branchErr == nil && branch != "" && (targetBranch == "" || branch == targetBranch) {
		dirty, dirtyErr := HasTrackedChanges(ctx, repoDir)
		if dirtyErr == nil && !dirty {
			remoteRef := "refs/remotes/origin/" + branch
			if _, refErr := RunGit(ctx, repoDir, "rev-parse", "--verify", remoteRef); refErr == nil {
				if _, ffErr := RunGit(ctx, repoDir, "merge", "--ff-only", remoteRef); ffErr == nil {
					if afterSHA, shaErr := HeadSHA(ctx, repoDir); shaErr == nil && afterSHA != beforeSHA {
						fastForwarded = true
						beforeSHA = afterSHA
					}
				}
			}
		}
	}

	if afterSHA, shaErr := HeadSHA(ctx, repoDir); shaErr == nil {
		beforeSHA = afterSHA
	}
	return SyncResult{
		Branch:        branch,
		HeadSHA:       beforeSHA,
		FastForwarded: fastForwarded,
		SyncedAt:      time.Now().UTC().Format(time.RFC3339),
	}, nil
}

// IntegrationWorktreePath returns the dedicated managed integration worktree
// directory (.worktrees/_integration) so merges never mutate the user's primary checkout.
func IntegrationWorktreePath(repoDir string) string {
	return filepath.Join(repoDir, ".worktrees", "_integration")
}

// EnsureWorktree creates or reuses a linked worktree at worktreeDir checked out
// on branchName (branching from baseBranch if branchName does not exist yet).
func EnsureWorktree(ctx context.Context, repoDir, worktreeDir, branchName, baseBranch string) error {
	if err := EnsureLocalExclude(ctx, repoDir, ".worktrees/"); err != nil {
		return fmt.Errorf("vcs: ensure local exclude: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(worktreeDir), 0o755); err != nil {
		return fmt.Errorf("vcs: mkdir worktrees parent: %w", err)
	}
	if _, err := os.Stat(filepath.Join(worktreeDir, ".git")); err == nil {
		return nil
	}
	// Check whether branch already exists.
	if _, err := RunGit(ctx, repoDir, "rev-parse", "--verify", "refs/heads/"+branchName); err == nil {
		_, err = RunGit(ctx, repoDir, "worktree", "add", worktreeDir, branchName)
		return err
	}
	if baseBranch == "" {
		baseBranch = "HEAD"
	}
	_, err := RunGit(ctx, repoDir, "worktree", "add", "-b", branchName, worktreeDir, baseBranch)
	return err
}

// WorktreeInfo summarizes a git worktree for the Worktrees delivery view.
type WorktreeInfo struct {
	Path     string `json:"path"`
	Branch   string `json:"branch"`
	HeadSHA  string `json:"head_sha"`
	Dirty    bool   `json:"dirty"`
	Prunable bool   `json:"prunable"`
}

// ListWorktrees parses `git worktree list --porcelain` and checks cleanliness.
func ListWorktrees(ctx context.Context, repoDir string) ([]WorktreeInfo, error) {
	out, err := RunGit(ctx, repoDir, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var list []WorktreeInfo
	var cur *WorktreeInfo
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			if cur != nil {
				list = append(list, *cur)
				cur = nil
			}
			continue
		}
		if strings.HasPrefix(line, "worktree ") {
			if cur != nil {
				list = append(list, *cur)
			}
			cur = &WorktreeInfo{Path: strings.TrimPrefix(line, "worktree ")}
		} else if cur != nil {
			switch {
			case strings.HasPrefix(line, "HEAD "):
				cur.HeadSHA = strings.TrimPrefix(line, "HEAD ")
			case strings.HasPrefix(line, "branch refs/heads/"):
				cur.Branch = strings.TrimPrefix(line, "branch refs/heads/")
			case strings.HasPrefix(line, "prunable"):
				cur.Prunable = true
			}
		}
	}
	if cur != nil {
		list = append(list, *cur)
	}
	for i := range list {
		if !list[i].Prunable {
			if dirty, err := HasTrackedChanges(ctx, list[i].Path); err == nil {
				list[i].Dirty = dirty
			}
		}
	}
	return list, nil
}

// ConfigureCredentialHelper installs a host-scoped git credential helper using
// the resolved durable cadence executable path (never hardcoding "!shepherd" or
// assuming cadence is on PATH). Refuses unapproved hosts fail-closed.
func ConfigureCredentialHelper(ctx context.Context, dir, repoURL, brokerURL, cadenceBin string, allowedHosts []string) error {
	host := hostallow.HostFromRepoURL(repoURL)
	if dir == "" || host == "" || brokerURL == "" {
		return nil
	}
	if !hostallow.Contains(allowedHosts, host) {
		return fmt.Errorf("vcs: refusing to install credential helper for %s: host not in allowed hosts", host)
	}
	if strings.TrimSpace(cadenceBin) == "" {
		cadenceBin = "cadence"
	}
	_, _ = RunGit(ctx, dir, "config", "--local", "--unset-all", "credential."+host+".helper")
	helper := fmt.Sprintf("!%q git-credential --url %q --host %q", cadenceBin, brokerURL, host)
	if _, err := RunGit(ctx, dir, "config", "--local", "--add", "credential."+host+".helper", helper); err != nil {
		return fmt.Errorf("vcs: install credential helper for %s: %w", host, err)
	}
	return nil
}
