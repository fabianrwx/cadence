package vcs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/fabianrwx/cadence/internal/hostallow"
)

var (
	ErrMergeConflict = errors.New("vcs: git merge conflict")
	ErrEmptyBranch   = errors.New("vcs: branch has no commits to integrate")
)

// TestResult captures the outcome of a pre- or post-merge test gate.
type TestResult struct {
	Command  string        `json:"command"`
	Passed   bool          `json:"passed"`
	Skipped  bool          `json:"skipped"`
	ExitCode int           `json:"exit_code"`
	Output   string        `json:"output"`
	Duration time.Duration `json:"duration"`
}

// DetectAndRunTests runs customCmd (if non-empty) or an auto-detected project
// test command inside dir with a scrubbed environment, Setpgid process-group
// timeout kill, and tail-preserving output truncation (keeping the final 8 KB
// where failure summaries appear).
func DetectAndRunTests(ctx context.Context, dir, customCmd string, timeout time.Duration) TestResult {
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	cmdline := strings.TrimSpace(customCmd)
	if cmdline == "" {
		cmdline = detectTestCommand(dir)
	}
	if cmdline == "" {
		return TestResult{Passed: true, Skipped: true}
	}

	start := time.Now()
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.Command("sh", "-c", cmdline)
	cmd.Dir = dir
	cmd.Env = testRunnerEnv()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	// Terminate the entire child process group on timeout/cancellation.
	doneCh := make(chan struct{})
	go func() {
		select {
		case <-runCtx.Done():
			if cmd.Process != nil {
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
				time.AfterFunc(2*time.Second, func() {
					_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
				})
			}
		case <-doneCh:
		}
	}()

	outBytes, err := cmd.CombinedOutput()
	close(doneCh)

	out := tailTruncate(string(outBytes), 8192)
	res := TestResult{
		Command:  cmdline,
		Output:   out,
		Duration: time.Since(start),
		Passed:   err == nil,
	}
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			res.ExitCode = exitErr.ExitCode()
		} else {
			res.ExitCode = 1
		}
	}
	return res
}

func detectTestCommand(dir string) string {
	exists := func(rel string) bool {
		_, err := os.Stat(filepath.Join(dir, rel))
		return err == nil
	}
	switch {
	case exists("go.mod"):
		return "go test ./..."
	case exists("Cargo.toml"):
		return "cargo test"
	case exists("package.json"):
		data, _ := os.ReadFile(filepath.Join(dir, "package.json"))
		if strings.Contains(string(data), `"test"`) {
			return "npm test -- --watch=false"
		}
		return ""
	case exists("pyproject.toml") || exists("pytest.ini"):
		return "pytest"
	default:
		return ""
	}
}

// testRunnerEnv passes toolchain vars without leaking Cadence daemon secrets.
func testRunnerEnv() []string {
	allowed := []string{
		"PATH=", "HOME=", "USER=", "TMPDIR=", "GOPATH=", "GOCACHE=", "GOMODCACHE=", "GOROOT=",
		"MISE_", "CARGO_", "RUSTUP_", "UV_", "NPM_CONFIG_", "npm_config_", "NODE_", "LANG=", "LC_",
	}
	env := []string{"CI=1", "GIT_TERMINAL_PROMPT=0"}
	for _, kv := range os.Environ() {
		for _, p := range allowed {
			if strings.HasPrefix(kv, p) {
				env = append(env, kv)
				break
			}
		}
	}
	return env
}

func tailTruncate(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	return "...(truncated earlier output)...\n" + s[len(s)-maxBytes:]
}

// EnsureIntegrationWorktree prepares a dedicated linked worktree at
// <repoDir>/.worktrees/_integration checked out on targetBranch (creating
// targetBranch from fallbackBase if needed) — never touching the primary checkout.
func EnsureIntegrationWorktree(ctx context.Context, repoDir, targetBranch, fallbackBase string) (string, error) {
	if err := EnsureLocalExclude(ctx, repoDir, ".worktrees/"); err != nil {
		return "", fmt.Errorf("vcs: ensure local exclude: %w", err)
	}
	intDir := IntegrationWorktreePath(repoDir)
	if err := os.MkdirAll(filepath.Dir(intDir), 0o755); err != nil {
		return "", err
	}

	// Ensure targetBranch ref exists.
	if _, err := RunGit(ctx, repoDir, "rev-parse", "--verify", "refs/heads/"+targetBranch); err != nil {
		if fallbackBase == "" {
			fallbackBase = "HEAD"
		}
		if _, err := RunGit(ctx, repoDir, "branch", targetBranch, fallbackBase); err != nil {
			return "", fmt.Errorf("vcs: create target branch %s: %w", targetBranch, err)
		}
	}

	// If integration worktree does not exist, add it detached so we can freely switch branches
	// even if the user's primary repoDir currently has main checked out!
	if _, err := os.Stat(filepath.Join(intDir, ".git")); err != nil {
		if _, err := RunGit(ctx, repoDir, "worktree", "add", "--detach", intDir, targetBranch); err != nil {
			return "", fmt.Errorf("vcs: add integration worktree: %w", err)
		}
	} else {
		// Clean any leftover merge state & reset detached HEAD to targetBranch tip.
		_, _ = RunGit(ctx, intDir, "merge", "--abort")
		if _, err := RunGit(ctx, intDir, "checkout", "--detach", targetBranch); err != nil {
			return "", fmt.Errorf("vcs: checkout %s in integration worktree: %w", targetBranch, err)
		}
		if _, err := RunGit(ctx, intDir, "reset", "--hard", targetBranch); err != nil {
			return "", fmt.Errorf("vcs: reset integration worktree: %w", err)
		}
		_, _ = RunGit(ctx, intDir, "clean", "-fd")
	}
	return intDir, nil
}

// MergeInIntegrationWorktree merges branchName into targetBranch inside the
// isolated .worktrees/_integration worktree, runs postMergeCheck (if non-nil)
// before advancing refs/heads/<targetBranch>, and atomically rolls back on
// conflict or failed post-merge verification.
//
// Because the merge runs on a detached HEAD in .worktrees/_integration and
// advances refs/heads/<targetBranch> via `git update-ref` only after tests pass,
// this works cleanly even when the developer has <targetBranch> checked out in repoDir!
func MergeInIntegrationWorktree(
	ctx context.Context,
	repoDir, branchName, targetBranch, fallbackBase, commitMsg string,
	postMergeCheck func(integrationDir string) error,
) (mergedSHA string, err error) {
	intDir, err := EnsureIntegrationWorktree(ctx, repoDir, targetBranch, fallbackBase)
	if err != nil {
		return "", err
	}

	preSHA, err := RunGit(ctx, repoDir, "rev-parse", "refs/heads/"+targetBranch)
	if err != nil {
		return "", fmt.Errorf("vcs: resolve pre-merge sha for %s: %w", targetBranch, err)
	}

	// Snapshot whether the primary checkout is cleanly sitting on targetBranch
	// BEFORE advancing refs/heads/<targetBranch>. Only if it is both on
	// targetBranch and 100% clean will we fast-forward its working tree below.
	primaryBranch, _ := CurrentBranch(ctx, repoDir)
	primaryDirty := true
	if primaryBranch == targetBranch {
		if d, dErr := HasTrackedChanges(ctx, repoDir); dErr == nil {
			primaryDirty = d
		}
	}

	if commitMsg == "" {
		commitMsg = fmt.Sprintf("Merge branch %q into %s", branchName, targetBranch)
	}
	if _, err := RunGit(ctx, intDir, "merge", "--no-ff", "-m", commitMsg, branchName); err != nil {
		_, _ = RunGit(ctx, intDir, "merge", "--abort")
		_, _ = RunGit(ctx, intDir, "reset", "--hard", preSHA)
		return "", fmt.Errorf("%w: %v", ErrMergeConflict, err)
	}

	candidateSHA, err := HeadSHA(ctx, intDir)
	if err != nil {
		return "", err
	}

	if postMergeCheck != nil {
		if checkErr := postMergeCheck(intDir); checkErr != nil {
			_, _ = RunGit(ctx, intDir, "reset", "--hard", preSHA)
			return "", checkErr
		}
	}

	// Atomically advance target branch ref using compare-and-swap (oldvalue = preSHA).
	if _, err := RunGit(ctx, repoDir, "update-ref", "refs/heads/"+targetBranch, candidateSHA, preSHA); err != nil {
		_, _ = RunGit(ctx, intDir, "reset", "--hard", preSHA)
		return "", fmt.Errorf("vcs: atomic update-ref %s: %w", targetBranch, err)
	}

	// If the primary checkout was cleanly sitting on targetBranch, safely
	// fast-forward its index + working tree via `git read-tree -u -m` (which
	// refuses to overwrite any concurrently modified or colliding file) so
	// `git status` is immediately clean and never tricks the user into reverting
	// the merge!
	if primaryBranch == targetBranch && !primaryDirty {
		_, _ = RunGit(ctx, repoDir, "read-tree", "-u", "-m", preSHA, candidateSHA)
	}

	return candidateSHA, nil
}

// CleanupStoryWorktree removes a story's linked worktree (only if clean) and
// deletes its branch once verified merged into targetBranch (works for both
// default branches and epic integration branches, even when HEAD is elsewhere).
func CleanupStoryWorktree(ctx context.Context, repoDir, worktreePath, branchName, targetBranch string) error {
	removeCleanWT := func(wt string) {
		if wt == "" {
			return
		}
		if _, err := os.Stat(wt); err == nil {
			dirty, err := HasTrackedChanges(ctx, wt)
			if err == nil && !dirty {
				_, _ = RunGit(ctx, repoDir, "worktree", "remove", wt)
			}
		}
	}
	removeCleanWT(worktreePath)
	if branchName != "" {
		// Also clean up any clean linked worktree still holding branchName
		// (never touching repoDir itself or .worktrees/_integration).
		if wts, err := ListWorktrees(ctx, repoDir); err == nil {
			repoAbs, _ := filepath.Abs(repoDir)
			intAbs, _ := filepath.Abs(IntegrationWorktreePath(repoDir))
			for _, wt := range wts {
				if wt.Branch != branchName {
					continue
				}
				wtAbs, _ := filepath.Abs(wt.Path)
				if wtAbs == repoAbs || wtAbs == intAbs {
					continue
				}
				removeCleanWT(wt.Path)
			}
		}
		// Never delete the currently checked-out branch in repoDir.
		if cur, err := CurrentBranch(ctx, repoDir); err == nil && cur == branchName {
			return nil
		}
		if targetBranch != "" && BranchIsMerged(ctx, repoDir, branchName, targetBranch) {
			_, _ = RunGit(ctx, repoDir, "branch", "-D", branchName)
		} else {
			_, _ = RunGit(ctx, repoDir, "branch", "-d", branchName)
		}
	}
	return nil
}

// PushBranch pushes branchName to origin using host-allowlisted, host-scoped HTTPS auth.
func PushBranch(ctx context.Context, repoDir, repoURL, branchName string, cred *Credential, allowedHosts []string) error {
	if cred != nil && !cred.IsZero() {
		host := hostallow.HostFromRepoURL(repoURL)
		if !hostallow.Contains(allowedHosts, host) {
			return fmt.Errorf("vcs: refusing to push %s: host %q is not in allowed hosts", branchName, host)
		}
	}
	cmd := exec.CommandContext(ctx, "git", "push", "-u", "origin", branchName)
	cmd.Dir = repoDir
	cmd.Env = MinimalGitEnv(GitAuthEnv(repoURL, cred)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := string(out)
		if cred != nil && cred.Password != "" {
			msg = strings.ReplaceAll(msg, cred.Password, "***")
		}
		return fmt.Errorf("vcs: git push %s failed: %s", branchName, strings.TrimSpace(msg))
	}
	return nil
}

// ParseGitHubOwnerRepo extracts (owner, repo) from an HTTPS or SSH GitHub remote URL.
func ParseGitHubOwnerRepo(repoURL string) (owner, repo string, ok bool) {
	u := strings.TrimSpace(repoURL)
	u = strings.TrimSuffix(u, ".git")
	switch {
	case strings.HasPrefix(u, "https://github.com/"):
		parts := strings.Split(strings.TrimPrefix(u, "https://github.com/"), "/")
		if len(parts) >= 2 && parts[0] != "" && parts[1] != "" {
			return parts[0], parts[1], true
		}
	case strings.HasPrefix(u, "git@github.com:"):
		parts := strings.Split(strings.TrimPrefix(u, "git@github.com:"), "/")
		if len(parts) >= 2 && parts[0] != "" && parts[1] != "" {
			return parts[0], parts[1], true
		}
	}
	return "", "", false
}

// --- Structured Unified Diff Parser (for inline line-by-line review UI) ---

type DiffFile struct {
	Path      string     `json:"path"`
	Additions int        `json:"additions"`
	Deletions int        `json:"deletions"`
	Lines     []DiffLine `json:"lines"`
}

type DiffLine struct {
	Type    string `json:"type"` // "hunk" | "add" | "del" | "context"
	OldLine int    `json:"old_line,omitempty"`
	NewLine int    `json:"new_line,omitempty"`
	Content string `json:"content"`
}

var hunkHeaderRegex = regexp.MustCompile(`^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@`)

// ParseUnifiedDiff converts raw `git diff` output into structured per-file lines
// with exact old/new line numbers for inline review commenting.
func ParseUnifiedDiff(raw string) []DiffFile {
	if strings.TrimSpace(raw) == "" {
		return []DiffFile{}
	}
	var files []DiffFile
	var cur *DiffFile
	oldLine, newLine := 0, 0

	for _, line := range strings.Split(raw, "\n") {
		if strings.HasPrefix(line, "diff --git ") {
			if cur != nil {
				files = append(files, *cur)
			}
			// Extract b/<path>
			path := ""
			if idx := strings.Index(line, " b/"); idx >= 0 {
				path = line[idx+3:]
			}
			cur = &DiffFile{Path: path, Lines: []DiffLine{}}
			continue
		}
		if cur == nil {
			continue
		}
		if strings.HasPrefix(line, "+++ b/") {
			cur.Path = strings.TrimPrefix(line, "+++ b/")
			continue
		}
		if strings.HasPrefix(line, "--- ") || strings.HasPrefix(line, "index ") ||
			strings.HasPrefix(line, "new file") || strings.HasPrefix(line, "deleted file") {
			continue
		}
		if m := hunkHeaderRegex.FindStringSubmatch(line); len(m) == 3 {
			oldLine, _ = strconv.Atoi(m[1])
			newLine, _ = strconv.Atoi(m[2])
			cur.Lines = append(cur.Lines, DiffLine{Type: "hunk", Content: line})
			continue
		}
		if strings.HasPrefix(line, "+") {
			cur.Additions++
			cur.Lines = append(cur.Lines, DiffLine{Type: "add", NewLine: newLine, Content: line[1:]})
			newLine++
		} else if strings.HasPrefix(line, "-") {
			cur.Deletions++
			cur.Lines = append(cur.Lines, DiffLine{Type: "del", OldLine: oldLine, Content: line[1:]})
			oldLine++
		} else if strings.HasPrefix(line, " ") {
			cur.Lines = append(cur.Lines, DiffLine{Type: "context", OldLine: oldLine, NewLine: newLine, Content: line[1:]})
			oldLine++
			newLine++
		}
	}
	if cur != nil {
		files = append(files, *cur)
	}
	return files
}
