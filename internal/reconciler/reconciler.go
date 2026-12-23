// Package reconciler runs per-project asynchronous delivery workers:
//   - Drains the durable merge queue inside .worktrees/_integration (no cross-project blocking)
//   - Runs pre- and post-merge test gates with automatic rollback + self-healing escalation
//   - Captures diff-derived StoryShape and records immutable story_outcomes
//   - Consolidates completed Epics into a single GitHub PR and syncs PR merge state.
package reconciler

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/fabianrwx/cadence/internal/domain"
	"github.com/fabianrwx/cadence/internal/events"
	"github.com/fabianrwx/cadence/internal/github"
	"github.com/fabianrwx/cadence/internal/secret"
	"github.com/fabianrwx/cadence/internal/store"
	"github.com/fabianrwx/cadence/internal/vcs"
)

// Reconciler manages one isolated background worker per project.
type Reconciler struct {
	store         *store.Store
	bus           *events.Bus
	encKey        []byte
	githubBaseURL string // optional override for tests/GHE
	tickInterval  time.Duration

	mu       sync.Mutex
	workers  map[string]chan struct{} // projectID -> coalescing kick channel
	projLock map[string]*sync.Mutex   // projectID -> serializes integration worktree access
	rootCtx  context.Context
}

func New(st *store.Store, bus *events.Bus, encKey []byte) *Reconciler {
	return &Reconciler{
		store:        st,
		bus:          bus,
		encKey:       encKey,
		tickInterval: 15 * time.Second,
		workers:      make(map[string]chan struct{}),
		projLock:     make(map[string]*sync.Mutex),
	}
}

func (r *Reconciler) projectMutex(projectID string) *sync.Mutex {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.projLock == nil {
		r.projLock = make(map[string]*sync.Mutex)
	}
	pm, ok := r.projLock[projectID]
	if !ok {
		pm = &sync.Mutex{}
		r.projLock[projectID] = pm
	}
	return pm
}

// Start recovers interrupted merges and launches the periodic project supervisor.
func (r *Reconciler) Start(ctx context.Context) {
	r.rootCtx = ctx
	if n, err := r.store.RequeueInterruptedMerges(ctx); err == nil && n > 0 {
		log.Printf("reconciler: requeued %d interrupted merge(s) on boot", n)
	}

	// Watch EventBus for instant wakeups whenever an issue is queued for merge.
	evCh, unsub := r.bus.Subscribe("")
	go func() {
		defer unsub()
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-evCh:
				if !ok {
					return
				}
				if ev.ProjectID != "" && (ev.Type == "issue.updated" || ev.Type == "merge.kick") {
					r.Kick(ev.ProjectID)
				}
			}
		}
	}()

	// Periodic discovery sweep for existing projects.
	go func() {
		r.kickAllProjects(ctx)
		ticker := time.NewTicker(r.tickInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				r.kickAllProjects(ctx)
			}
		}
	}()
}

// Kick wakes (or spawns) the dedicated per-project worker without blocking.
func (r *Reconciler) Kick(projectID string) {
	if projectID == "" {
		return
	}
	r.mu.Lock()
	ch, ok := r.workers[projectID]
	if !ok {
		ch = make(chan struct{}, 1)
		r.workers[projectID] = ch
		ctx := r.rootCtx
		if ctx == nil {
			ctx = context.Background()
		}
		go r.runProjectWorker(ctx, projectID, ch)
	}
	r.mu.Unlock()

	select {
	case ch <- struct{}{}:
	default:
	}
}

func (r *Reconciler) kickAllProjects(ctx context.Context) {
	projects, err := r.store.ListProjects(ctx)
	if err != nil {
		return
	}
	for _, p := range projects {
		r.Kick(p.ID)
	}
}

func (r *Reconciler) runProjectWorker(ctx context.Context, projectID string, wake <-chan struct{}) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-wake:
			r.ProcessProjectOnce(ctx, projectID)
		}
	}
}

// ProcessProjectOnce drains all queued merges for one project and checks epic
// finalization & PR status sync. Safe to call synchronously in tests or API triggers.
func (r *Reconciler) ProcessProjectOnce(ctx context.Context, projectID string) {
	pm := r.projectMutex(projectID)
	pm.Lock()
	defer pm.Unlock()

	proj, err := r.store.GetProjectByKeyOrID(ctx, projectID)
	if err != nil {
		return
	}

	// Drain every queued merge for this project sequentially (while other projects run in parallel).
	for {
		iss, claimed, err := r.store.ClaimNextQueuedMerge(ctx, proj.ID)
		if err != nil || !claimed {
			break
		}
		r.bus.Publish(events.Event{Type: "merge.progress", ProjectID: proj.ID, EntityID: iss.ID, Payload: iss})
		r.executeMerge(ctx, proj, iss)
	}

	// Finalize any newly completed epics and sync open PR states.
	r.reconcileEpics(ctx, proj)
}

func (r *Reconciler) executeMerge(ctx context.Context, proj store.Project, iss store.Issue) {
	if proj.RootDir == "" {
		r.failMerge(ctx, proj, iss, "Project root_dir is not configured; cannot merge branch automatically.", false)
		return
	}
	if _, err := vcs.HeadSHA(ctx, proj.RootDir); err != nil {
		r.failMerge(ctx, proj, iss, fmt.Sprintf("Project root_dir %q is not a valid git repository.", proj.RootDir), false)
		return
	}

	targetBranch := proj.DefaultBranch
	if targetBranch == "" {
		targetBranch = "main"
	}
	if iss.EpicID != "" {
		if epics, err := r.store.ListEpics(ctx, proj.ID, proj.Key); err == nil {
			for _, ep := range epics {
				if ep.ID == iss.EpicID && ep.IntegrationBranch != "" {
					targetBranch = ep.IntegrationBranch
					break
				}
			}
		}
	}

	// Ensure target branch exists before classifying.
	if _, err := vcs.RunGit(ctx, proj.RootDir, "rev-parse", "--verify", "refs/heads/"+targetBranch); err != nil {
		_, _ = vcs.RunGit(ctx, proj.RootDir, "branch", targetBranch, proj.DefaultBranch)
	}

	state, err := vcs.ClassifyBranchIntegration(ctx, proj.RootDir, iss.BranchName, targetBranch)
	if err != nil {
		r.failMerge(ctx, proj, iss, fmt.Sprintf("Cannot inspect branch %q against %q: %v", iss.BranchName, targetBranch, err), false)
		return
	}
	if state == vcs.IntegrationEmpty {
		r.failMerge(ctx, proj, iss, fmt.Sprintf("Branch %q has zero commits on top of %q — refusing phantom merge.", iss.BranchName, targetBranch), false)
		return
	}

	// Capture diff-derived StoryShape BEFORE branch cleanup!
	shapeKey := string(iss.Discipline)
	if shape, err := vcs.DetectStoryShape(ctx, proj.RootDir, iss.BranchName, targetBranch); err == nil {
		shapeKey = shape.Key(string(iss.Discipline))
	}

	// Pre-merge test gate inside story worktree (if present).
	if iss.WorktreePath != "" {
		preRes := vcs.DetectAndRunTests(ctx, iss.WorktreePath, proj.TestCommand, 2*time.Minute)
		if !preRes.Passed {
			r.failMerge(ctx, proj, iss, fmt.Sprintf("Pre-merge test gate failed (%s, exit %d):\n```\n%s\n```", preRes.Command, preRes.ExitCode, preRes.Output), true)
			return
		}
	}

	var mergedSHA string
	if state == vcs.IntegrationAlreadyMerged {
		mergedSHA, _ = vcs.RunGit(ctx, proj.RootDir, "rev-parse", "refs/heads/"+targetBranch)
	} else {
		commitMsg := fmt.Sprintf("Merge %s: %s (%s)", iss.Key, iss.Title, iss.BranchName)
		var postErr error
		mergedSHA, err = vcs.MergeInIntegrationWorktree(
			ctx, proj.RootDir, iss.BranchName, targetBranch, proj.DefaultBranch, commitMsg,
			func(intDir string) error {
				res := vcs.DetectAndRunTests(ctx, intDir, proj.TestCommand, 2*time.Minute)
				if !res.Passed {
					postErr = fmt.Errorf("post-merge regression gate failed (%s, exit %d):\n```\n%s\n```", res.Command, res.ExitCode, res.Output)
					return postErr
				}
				return nil
			},
		)
		if err != nil {
			healable := !errors.Is(err, vcs.ErrMergeConflict) && postErr != nil
			r.failMerge(ctx, proj, iss, err.Error(), healable)
			return
		}
	}

	// Green merge! Record verified merged_sha, shape_key, and transition to done.
	iss.Status = domain.StatusDone
	iss.MergeState = domain.MergeMerged
	iss.MergedSHA = mergedSHA
	iss.ShapeKey = shapeKey
	iss.NeedsHuman = false
	iss.HumanReason = ""
	updated, err := r.store.UpdateIssue(ctx, iss, "")
	if err != nil {
		log.Printf("reconciler: mark done %s: %v", iss.Key, err)
		return
	}

	_ = r.store.RecordHistory(ctx, store.IssueHistory{
		ID:        uuid.NewString(),
		ProjectID: proj.ID,
		IssueID:   updated.ID,
		Field:     "merged_sha",
		OldValue:  "",
		NewValue:  mergedSHA,
	})
	_, _ = r.store.CreateComment(ctx, store.IssueComment{
		ID:        uuid.NewString(),
		ProjectID: proj.ID,
		IssueID:   updated.ID,
		Kind:      domain.CommentSystem,
		Body:      fmt.Sprintf("Merged `%s` into `%s` at `%s` (tests green).", iss.BranchName, targetBranch, shortSHA(mergedSHA)),
	})

	// Record immutable story_outcomes telemetry row.
	r.recordOutcome(ctx, proj, updated, "done")

	// Safely clean up clean worktree and merged branch, then clear worktree_path
	// once verified removed from disk so done issues don't carry stale paths.
	_ = vcs.CleanupStoryWorktree(ctx, proj.RootDir, iss.WorktreePath, iss.BranchName, targetBranch)
	if updated.WorktreePath != "" {
		if _, statErr := os.Stat(updated.WorktreePath); os.IsNotExist(statErr) {
			updated.WorktreePath = ""
			if cleared, uErr := r.store.UpdateIssue(ctx, updated, ""); uErr == nil {
				updated = cleared
			}
		}
	}

	r.bus.Publish(events.Event{Type: "issue.updated", ProjectID: proj.ID, EntityID: updated.ID, Payload: updated})
	r.bus.Publish(events.Event{Type: "merge.progress", ProjectID: proj.ID, EntityID: updated.ID, Payload: updated})
}

func (r *Reconciler) failMerge(ctx context.Context, proj store.Project, iss store.Issue, reason string, allowHeal bool) {
	if allowHeal && proj.MaxHealAttempts > 0 && iss.HealAttempts < proj.MaxHealAttempts {
		iss.HealAttempts++
		iss.Status = domain.StatusInProgress
		iss.MergeState = domain.MergeFailed
		iss.NeedsHuman = false
		iss.HumanReason = ""
	} else {
		iss.Status = domain.StatusEscalated
		iss.MergeState = domain.MergeFailed
		iss.NeedsHuman = true
		iss.HumanReason = truncateStr(reason, 220)
	}
	updated, err := r.store.UpdateIssue(ctx, iss, "")
	if err != nil {
		return
	}
	_, _ = r.store.CreateComment(ctx, store.IssueComment{
		ID:        uuid.NewString(),
		ProjectID: proj.ID,
		IssueID:   updated.ID,
		Kind:      domain.CommentEscalation,
		Body:      fmt.Sprintf("**Merge Queue %s** (heal attempt %d/%d)\n\n%s", updated.Status, updated.HealAttempts, proj.MaxHealAttempts, reason),
	})
	if updated.Status == domain.StatusEscalated {
		r.recordOutcome(ctx, proj, updated, "escalated")
	}
	r.bus.Publish(events.Event{Type: "issue.updated", ProjectID: proj.ID, EntityID: updated.ID, Payload: updated})
	r.bus.Publish(events.Event{Type: "merge.progress", ProjectID: proj.ID, EntityID: updated.ID, Payload: updated})
}

func (r *Reconciler) recordOutcome(ctx context.Context, proj store.Project, iss store.Issue, terminal string) {
	var provider, model string
	if iss.AssignedAgentID != "" {
		if agents, err := r.store.ListAgents(ctx, proj.ID); err == nil {
			for _, a := range agents {
				if a.ID == iss.AssignedAgentID {
					provider, model = a.Provider, a.Model
					break
				}
			}
		}
	}
	var durationSec int64
	var earliest time.Time
	if runs, err := r.store.ListRunsByIssue(ctx, iss.ID); err == nil {
		for _, run := range runs {
			if t, pErr := parseTimestamp(run.StartedAt); pErr == nil {
				if earliest.IsZero() || t.Before(earliest) {
					earliest = t
				}
			}
		}
	}
	if earliest.IsZero() {
		if t, pErr := parseTimestamp(iss.CreatedAt); pErr == nil {
			earliest = t
		}
	}
	if !earliest.IsZero() {
		elapsed := time.Since(earliest)
		if elapsed > 0 {
			durationSec = int64(elapsed.Seconds())
			if durationSec == 0 {
				durationSec = 1
			}
		}
	}

	_ = r.store.RecordStoryOutcome(ctx, store.StoryOutcome{
		ID:             uuid.NewString(),
		ProjectID:      proj.ID,
		IssueID:        iss.ID,
		AgentProvider:  provider,
		AgentModel:     model,
		Discipline:     string(iss.Discipline),
		StoryPoints:    iss.StoryPoints,
		ShapeKey:       iss.ShapeKey,
		TerminalStatus: terminal,
		FirstPassClean: terminal == "done" && iss.ReviewRounds == 0 && iss.HealAttempts == 0,
		ReviewRounds:   iss.ReviewRounds,
		HealAttempts:   iss.HealAttempts,
		TokensTotal:    iss.TokensIn + iss.TokensOut,
		CostUSD:        iss.CostUSD,
		DurationSec:    durationSec,
	})
}

func parseTimestamp(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, errors.New("empty timestamp")
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, nil
	}
	return time.Parse(time.RFC3339, s)
}

// FinalizeEpic pushes an epic's consolidated integration branch and opens one
// idempotent GitHub Pull Request targeting project.DefaultBranch.
func (r *Reconciler) FinalizeEpic(ctx context.Context, proj store.Project, ep store.Epic, issues []store.Issue) error {
	if ep.IntegrationBranch == "" || proj.RootDir == "" {
		return nil
	}
	// Verify integration branch exists locally.
	if _, err := vcs.RunGit(ctx, proj.RootDir, "rev-parse", "--verify", "refs/heads/"+ep.IntegrationBranch); err != nil {
		return nil
	}

	owner, repo, isGitHub := vcs.ParseGitHubOwnerRepo(proj.RepoURL)
	var cred *vcs.Credential
	var rawToken string
	if proj.GitCredentialEncrypted != "" && len(r.encKey) == 32 {
		if pt, err := secret.Decrypt(proj.GitCredentialEncrypted, r.encKey); err == nil && pt != "" {
			rawToken = pt
			user := proj.GitUsername
			if user == "" {
				user = "x-access-token"
			}
			cred = &vcs.Credential{Username: user, Password: pt}
		}
	}

	if proj.RepoURL != "" {
		if err := vcs.PushBranch(ctx, proj.RootDir, proj.RepoURL, ep.IntegrationBranch, cred, proj.AllowedHosts); err != nil {
			_ = r.store.UpdateEpicIntegration(ctx, proj.ID, ep.ID, "integrating", ep.PRNumber, ep.PRURL, ep.PRState, ep.FinalizedAt, err.Error())
			return err
		}
	}

	if isGitHub && rawToken != "" {
		gh := github.NewClient(rawToken, r.githubBaseURL)
		var body strings.Builder
		var linkedGHNumbers []int
		fmt.Fprintf(&body, "## %s: %s\n\n%s\n\n### Included Issues\n", ep.Key, ep.Title, ep.Description)
		for _, iss := range issues {
			if iss.EpicID == ep.ID && iss.Status != domain.StatusCanceled {
				if iss.GitHubIssueNumber > 0 {
					fmt.Fprintf(&body, "- [x] **%s** %s (`%s`) — Closes #%d\n", iss.Key, iss.Title, shortSHA(iss.MergedSHA), iss.GitHubIssueNumber)
					linkedGHNumbers = append(linkedGHNumbers, iss.GitHubIssueNumber)
				} else {
					fmt.Fprintf(&body, "- [x] **%s** %s (`%s`)\n", iss.Key, iss.Title, shortSHA(iss.MergedSHA))
				}
			}
		}
		pr, err := gh.EnsurePullRequest(ctx, owner, repo, ep.IntegrationBranch, proj.DefaultBranch, fmt.Sprintf("%s: %s", ep.Key, ep.Title), body.String())
		if err != nil {
			_ = r.store.UpdateEpicIntegration(ctx, proj.ID, ep.ID, "integrating", ep.PRNumber, ep.PRURL, ep.PRState, ep.FinalizedAt, err.Error())
			return err
		}
		// Notify any linked GitHub issues that their consolidated PR is now open.
		for _, ghNum := range linkedGHNumbers {
			_ = gh.CreateIssueComment(ctx, owner, repo, ghNum, fmt.Sprintf("🚀 Cadence opened consolidated PR #%d (%s) for Epic **%s**.", pr.Number, pr.HTMLURL, ep.Key))
		}
		now := time.Now().UTC().Format(time.RFC3339Nano)
		_ = r.store.UpdateEpicIntegration(ctx, proj.ID, ep.ID, "pr_open", pr.Number, pr.HTMLURL, pr.EffectiveState(), now, "")
		ep.Status = "pr_open"
		ep.PRNumber = pr.Number
		ep.PRURL = pr.HTMLURL
		ep.PRState = pr.EffectiveState()
		ep.FinalizedAt = now
		r.bus.Publish(events.Event{Type: "epic.updated", ProjectID: proj.ID, EntityID: ep.ID, Payload: ep})
		return nil
	}

	// Local-only repo without GitHub remote: mark epic integrating/ready cleanly.
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_ = r.store.UpdateEpicIntegration(ctx, proj.ID, ep.ID, "integrating", ep.PRNumber, ep.PRURL, "local", now, "")
	r.bus.Publish(events.Event{Type: "epic.updated", ProjectID: proj.ID, EntityID: ep.ID})
	return nil
}

// MergeEpicToDefault merges an Epic's consolidated integration branch into the
// project's default branch (e.g. main) inside .worktrees/_integration without
// mutating the user's primary checkout, then marks the Epic done.
func (r *Reconciler) MergeEpicToDefault(ctx context.Context, proj store.Project, ep store.Epic) (string, error) {
	if strings.TrimSpace(proj.RootDir) == "" {
		return "", errors.New("reconciler: project root_dir is not configured")
	}
	if strings.TrimSpace(ep.IntegrationBranch) == "" {
		return "", errors.New("reconciler: epic has no integration branch")
	}
	target := strings.TrimSpace(proj.DefaultBranch)
	if target == "" {
		target = "main"
	}

	pm := r.projectMutex(proj.ID)
	pm.Lock()
	defer pm.Unlock()

	if ep.Status == "merged" {
		if sha, shaErr := vcs.RunGit(ctx, proj.RootDir, "rev-parse", "refs/heads/"+target); shaErr == nil {
			return strings.TrimSpace(sha), nil
		}
	}

	if _, err := vcs.RunGit(ctx, proj.RootDir, "rev-parse", "--verify", "refs/heads/"+ep.IntegrationBranch); err != nil {
		return "", fmt.Errorf("reconciler: integration branch %q does not exist locally", ep.IntegrationBranch)
	}

	state, err := vcs.ClassifyBranchIntegration(ctx, proj.RootDir, ep.IntegrationBranch, target)
	if err != nil {
		return "", err
	}

	var mergedSHA string
	switch state {
	case vcs.IntegrationEmpty:
		return "", fmt.Errorf("reconciler: epic branch %q has zero commits ahead of %q", ep.IntegrationBranch, target)
	case vcs.IntegrationAlreadyMerged:
		sha, shaErr := vcs.RunGit(ctx, proj.RootDir, "rev-parse", "refs/heads/"+target)
		if shaErr != nil {
			return "", shaErr
		}
		mergedSHA = strings.TrimSpace(sha)
	default:
		commitMsg := fmt.Sprintf("Merge epic %s: %s", ep.Key, ep.Title)
		sha, mergeErr := vcs.MergeInIntegrationWorktree(ctx, proj.RootDir, ep.IntegrationBranch, target, target, commitMsg, nil)
		if mergeErr != nil {
			_ = r.store.UpdateEpicIntegration(ctx, proj.ID, ep.ID, "integrating", ep.PRNumber, ep.PRURL, ep.PRState, ep.FinalizedAt, mergeErr.Error())
			r.bus.Publish(events.Event{Type: "epic.updated", ProjectID: proj.ID, EntityID: ep.ID})
			return "", mergeErr
		}
		mergedSHA = sha
	}

	// Safely remove the merged epic integration branch (only after verified merged
	// into target and never if currently checked out in proj.RootDir).
	_ = vcs.CleanupStoryWorktree(ctx, proj.RootDir, "", ep.IntegrationBranch, target)

	now := time.Now().UTC().Format(time.RFC3339Nano)
	if err := r.store.UpdateEpicIntegration(ctx, proj.ID, ep.ID, "merged", ep.PRNumber, ep.PRURL, "merged", now, ""); err != nil {
		return "", err
	}
	ep.Status = "merged"
	ep.PRState = "merged"
	ep.FinalizedAt = now
	ep.FinalizeError = ""
	r.bus.Publish(events.Event{Type: "epic.updated", ProjectID: proj.ID, EntityID: ep.ID, Payload: ep})
	return mergedSHA, nil
}

func (r *Reconciler) reconcileEpics(ctx context.Context, proj store.Project) {
	epics, err := r.store.ListEpics(ctx, proj.ID, proj.Key)
	if err != nil || len(epics) == 0 {
		return
	}
	issues, err := r.store.ListIssues(ctx, proj.ID)
	if err != nil {
		return
	}

	for _, ep := range epics {
		if ep.Status == "open" && store.IsEpicComplete(issues, ep.ID) {
			_ = r.FinalizeEpic(ctx, proj, ep, issues)
			continue
		}
		// Poll GitHub PR status for open epic PRs to detect human merge on GitHub!
		if ep.Status == "pr_open" && ep.PRNumber > 0 && proj.GitCredentialEncrypted != "" && len(r.encKey) == 32 {
			owner, repo, ok := vcs.ParseGitHubOwnerRepo(proj.RepoURL)
			if !ok {
				continue
			}
			pt, err := secret.Decrypt(proj.GitCredentialEncrypted, r.encKey)
			if err != nil || pt == "" {
				continue
			}
			gh := github.NewClient(pt, r.githubBaseURL)
			pr, err := gh.GetPullRequest(ctx, owner, repo, ep.PRNumber)
			if err != nil {
				continue
			}
			eff := pr.EffectiveState()
			if eff != ep.PRState {
				nextStatus := ep.Status
				if eff == "merged" {
					nextStatus = "merged"
				} else if eff == "closed" {
					nextStatus = "canceled"
				}
				_ = r.store.UpdateEpicIntegration(ctx, proj.ID, ep.ID, nextStatus, pr.Number, pr.HTMLURL, eff, ep.FinalizedAt, "")
				r.bus.Publish(events.Event{Type: "epic.updated", ProjectID: proj.ID, EntityID: ep.ID})
			}
		}
	}
}

func shortSHA(sha string) string {
	if len(sha) > 10 {
		return sha[:10]
	}
	return sha
}

func truncateStr(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}
