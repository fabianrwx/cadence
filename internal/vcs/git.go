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

// CloneRepo clones repoURL into targetDir using host-allowlisted, host-scoped HTTPS auth.
func CloneRepo(ctx context.Context, repoURL, targetDir string, cred *Credential, allowedHosts []string) error {
	if repoURL == "" || targetDir == "" {
		return errors.New("vcs: repoURL and targetDir are required")
	}
	if cred != nil && !cred.IsZero() {
		host := hostallow.HostFromRepoURL(repoURL)
		if !hostallow.Contains(allowedHosts, host) {
			return fmt.Errorf("vcs: refusing to clone %s: host %q is not in project's allowed hosts", repoURL, host)
		}
	}
	if err := os.MkdirAll(filepath.Dir(targetDir), 0o755); err != nil {
		return fmt.Errorf("vcs: mkdir parent: %w", err)
	}
	cmd := exec.CommandContext(ctx, "git", "clone", "--quiet", repoURL, targetDir)
	cmd.Env = MinimalGitEnv(GitAuthEnv(repoURL, cred)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := string(out)
		if cred != nil && cred.Password != "" {
			msg = strings.ReplaceAll(msg, cred.Password, "***")
		}
		return fmt.Errorf("vcs: git clone failed: %s", strings.TrimSpace(msg))
	}
	return nil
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
