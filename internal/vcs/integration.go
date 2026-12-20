package vcs

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// IntegrationState classifies a branch relative to its integration target.
type IntegrationState string

const (
	IntegrationPending       IntegrationState = "pending"
	IntegrationAlreadyMerged IntegrationState = "already_merged"
	IntegrationEmpty         IntegrationState = "empty"
)

// ClassifyBranchIntegration distinguishes pending work, already-merged work,
// and empty/unimplemented branches (tip on target's first-parent line).
func ClassifyBranchIntegration(ctx context.Context, repoDir, branch, target string) (IntegrationState, error) {
	if branch == "" || target == "" {
		return "", errors.New("vcs: branch and target are required")
	}
	tip, err := RunGit(ctx, repoDir, "rev-parse", "--verify", branch+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("vcs: branch %s not found: %w", branch, err)
	}
	tip = strings.TrimSpace(tip)
	if _, err := RunGit(ctx, repoDir, "rev-parse", "--verify", target+"^{commit}"); err != nil {
		return "", fmt.Errorf("vcs: target %s not found: %w", target, err)
	}
	if !BranchIsMerged(ctx, repoDir, branch, target) {
		return IntegrationPending, nil
	}
	firstParent, err := RunGit(ctx, repoDir, "rev-list", "--first-parent", target)
	if err != nil {
		return "", fmt.Errorf("vcs: rev-list %s: %w", target, err)
	}
	for line := range strings.SplitSeq(firstParent, "\n") {
		if strings.TrimSpace(line) == tip {
			return IntegrationEmpty, nil
		}
	}
	return IntegrationAlreadyMerged, nil
}

// EmptyHandoff describes a zero-commit branch submitted for QA review.
type EmptyHandoff struct {
	Branch string
	Target string
}

func (e EmptyHandoff) Message() string {
	return fmt.Sprintf("branch %q has no commits on top of %q — commit your work and submit again", e.Branch, e.Target)
}

// CheckHandoffBranch rejects branches with 0 commits ahead of target.
func CheckHandoffBranch(ctx context.Context, repoDir, branch, target string) (EmptyHandoff, bool) {
	if repoDir == "" || branch == "" || target == "" || branch == target {
		return EmptyHandoff{}, false
	}
	ahead, _, err := BranchAheadBehind(ctx, repoDir, branch, target)
	if err != nil || ahead > 0 {
		return EmptyHandoff{}, false
	}
	return EmptyHandoff{Branch: branch, Target: target}, true
}

// StoryShape captures cross-cutting codebase areas modified by a branch diff.
type StoryShape struct {
	TouchesSchema bool
	TouchesUI     bool
}

func (s StoryShape) Key(discipline string) string {
	parts := []string{discipline}
	if s.TouchesSchema {
		parts = append(parts, "schema")
	}
	if s.TouchesUI {
		parts = append(parts, "ui")
	}
	return strings.Join(parts, "+")
}

// ChangedPathsBetween returns files changed between target and branch via merge-base.
func ChangedPathsBetween(ctx context.Context, repoDir, branch, target string) ([]string, error) {
	if repoDir == "" || branch == "" {
		return nil, errors.New("vcs: repoDir and branch are required")
	}
	if target == "" {
		target = "main"
	}
	out, err := RunGit(ctx, repoDir, "diff", "--name-only", target+"..."+branch)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			paths = append(paths, line)
		}
	}
	return paths, nil
}

// DetectStoryShape classifies a branch diff into schema/ui cross-cutting flags.
func DetectStoryShape(ctx context.Context, repoDir, branch, target string) (StoryShape, error) {
	paths, err := ChangedPathsBetween(ctx, repoDir, branch, target)
	if err != nil {
		return StoryShape{}, err
	}
	var shape StoryShape
	for _, p := range paths {
		lower := strings.ToLower(p)
		if strings.Contains(lower, "/migrations/") || strings.HasSuffix(lower, ".sql") {
			shape.TouchesSchema = true
		}
		if strings.Contains(lower, "/web/") ||
			strings.Contains(lower, "/components/") ||
			strings.HasSuffix(lower, ".tsx") ||
			strings.HasSuffix(lower, ".jsx") ||
			strings.HasSuffix(lower, ".css") ||
			strings.HasSuffix(lower, ".html") {
			shape.TouchesUI = true
		}
	}
	return shape, nil
}

// DiffBranch returns the unified diff of branch relative to target's merge-base.
func DiffBranch(ctx context.Context, repoDir, branch, target string) (string, error) {
	if repoDir == "" || branch == "" || target == "" {
		return "", errors.New("vcs: repoDir, branch, and target are required")
	}
	return RunGit(ctx, repoDir, "diff", target+"..."+branch)
}
