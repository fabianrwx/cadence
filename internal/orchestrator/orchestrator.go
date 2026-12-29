// Package orchestrator implements Cadence's closed-loop autonomous SDLC engine:
//   1. Boot crash recovery + Heartbeat Stall Watchdog for hung runs
//   2. Live @Agent comment & inline-diff directive execution (--resume)
//   3. Automatic independent QA Reviewer dispatch when issues enter in_review
//   4. Automatic Developer rework/heal resume after QA rejection or merge failure
//   5. Learned-router automatic advancement of newly unblocked backlog stories
//   6. Lead Architect Epic Decomposition briefed with ShapeDigest friction data
package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/fabianrwx/cadence/internal/domain"
	"github.com/fabianrwx/cadence/internal/events"
	"github.com/fabianrwx/cadence/internal/intelligence"
	"github.com/fabianrwx/cadence/internal/runner"
	"github.com/fabianrwx/cadence/internal/store"
	"github.com/fabianrwx/cadence/internal/vcs"
)

// LiveStreamItem represents one normalized live event captured during an Epic
// decomposition or Lead Architect chat turn.
type LiveStreamItem struct {
	Seq       int    `json:"seq"`
	Kind      string `json:"kind"`
	Text      string `json:"text,omitempty"`
	ToolName  string `json:"tool_name,omitempty"`
	ToolInput string `json:"tool_input,omitempty"`
	Timestamp string `json:"timestamp"`
}

// EpicDecomposeRun tracks an active or recent Lead Architect Epic decomposition
// with real-time stream events, token/cost telemetry, and cancellation support.
type EpicDecomposeRun struct {
	EpicID          string           `json:"epic_id"`
	EpicKey         string           `json:"epic_key"`
	EpicTitle       string           `json:"epic_title"`
	ProjectID       string           `json:"project_id"`
	AgentName       string           `json:"agent_name"`
	AgentHandle     string           `json:"agent_handle"`
	Provider        string           `json:"provider"`
	Model           string           `json:"model"`
	Status          string           `json:"status"` // "running" | "succeeded" | "failed" | "canceled"
	TokensIn        int64            `json:"tokens_in"`
	TokensOut       int64            `json:"tokens_out"`
	CacheReadTokens int64            `json:"cache_read_tokens"`
	CostUSD         float64          `json:"cost_usd"`
	ExitCode        int              `json:"exit_code"`
	Error           string           `json:"error,omitempty"`
	StartedAt       string           `json:"started_at"`
	FinishedAt      string           `json:"finished_at,omitempty"`
	Events          []LiveStreamItem `json:"events"`
}

// Orchestrator reacts to domain events on the EventBus to drive autonomous
// multi-agent handoffs without blocking HTTP/MCP handlers.
type Orchestrator struct {
	store        *store.Store
	bus          *events.Bus
	runs         *runner.Manager
	execRunner   runner.Runner
	baseAPIURL   string
	ensureMCP    func(ctx context.Context, projKey string) error
	stallTimeout time.Duration

	mu              sync.Mutex
	preQARunning    map[string]bool               // issueID -> active Pre-QA gate guard
	decomposing     map[string]bool               // epicID -> active decomposition guard
	decomposeRuns   map[string]*EpicDecomposeRun  // epicID -> live/recent run snapshot
	decomposeHandle map[string]runner.RunHandle   // epicID -> active handle for cancellation
	archTurns       map[string]*activeArchTurn    // projectID -> active architect chat turn
}

// SetEnsureMCPHook registers an optional callback that auto-provisions the
// project's initial .mcp.json before Lead Architect runs when no API token
// exists yet (never rotating an already-configured token).
func (o *Orchestrator) SetEnsureMCPHook(fn func(ctx context.Context, projKey string) error) {
	o.mu.Lock()
	o.ensureMCP = fn
	o.mu.Unlock()
}

func New(st *store.Store, bus *events.Bus, runs *runner.Manager, execRunner runner.Runner, baseAPIURL string) *Orchestrator {
	if execRunner == nil {
		execRunner = runner.NewLocalExecRunner()
	}
	return &Orchestrator{
		store:           st,
		bus:             bus,
		runs:            runs,
		execRunner:      execRunner,
		baseAPIURL:      strings.TrimRight(baseAPIURL, "/"),
		stallTimeout:    15 * time.Minute,
		preQARunning:    make(map[string]bool),
		decomposing:     make(map[string]bool),
		decomposeRuns:   make(map[string]*EpicDecomposeRun),
		decomposeHandle: make(map[string]runner.RunHandle),
		archTurns:       make(map[string]*activeArchTurn),
	}
}

// Start recovers interrupted runs, launches the stall watchdog, and begins
// subscribing to EventBus events for reactive SDLC orchestration.
func (o *Orchestrator) Start(ctx context.Context) {
	if n, err := o.store.RecoverInterruptedRuns(ctx); err == nil && n > 0 {
		log.Printf("orchestrator: recovered %d interrupted agent run(s) on boot", n)
	}

	// Heartbeat Stall Watchdog.
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				o.CheckStalledRuns(ctx)
			}
		}
	}()

	// Reactive SDLC event loop.
	evCh, unsub := o.bus.Subscribe("")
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
				o.handleEvent(ctx, ev)
			}
		}
	}()
}

func (o *Orchestrator) handleEvent(ctx context.Context, ev events.Event) {
	switch ev.Type {
	case "run.queued":
		// Queued @Agent comment directive from service.AddComment -> launch immediately!
		if runRec, ok := ev.Payload.(store.AgentRun); ok && runRec.Kind == "directive" {
			go o.dispatchQueuedDirective(ctx, runRec)
		}

	case "issue.updated":
		iss, ok := ev.Payload.(store.Issue)
		if !ok {
			return
		}
		go o.reactToIssueUpdate(ctx, iss, "")

	case "run.finished":
		// Re-check issue transitions strictly AFTER the finishing run released
		// its active slot (prevents the race where an agent calls MCP
		// submit_for_review or submit_qa_verdict right before exiting).
		m, ok := ev.Payload.(map[string]any)
		if !ok {
			return
		}
		issueID, _ := m["issue_id"].(string)
		finishedKind, _ := m["kind"].(string)
		if issueID == "" || ev.ProjectID == "" {
			return
		}
		go func() {
			iss, err := o.store.GetIssue(ctx, ev.ProjectID, issueID)
			if err != nil {
				return
			}
			o.reactToIssueUpdate(ctx, iss, finishedKind)
		}()
	}
}

func (o *Orchestrator) dispatchQueuedDirective(ctx context.Context, queued store.AgentRun) {
	proj, err := o.store.GetProjectByKeyOrID(ctx, queued.ProjectID)
	if err != nil {
		return
	}
	iss, err := o.store.GetIssue(ctx, proj.ID, queued.IssueID)
	if err != nil {
		return
	}
	if o.runs.HasActiveIssueRun(iss.ID) {
		return
	}

	prompt := fmt.Sprintf(
		"You received a direct @mention instruction on %s (%s):\n\n%s\n\n"+
			"Inspect the worktree, apply any requested changes, run tests, commit if you edited files, and reply concisely.",
		iss.Key, iss.Title, queued.PromptSummary,
	)

	_, err = o.runs.Dispatch(ctx, runner.DispatchInput{
		ProjectKey:    proj.Key,
		IssueKey:      iss.Key,
		AgentID:       queued.AgentID,
		ExistingRunID: queued.ID,
		Kind:          "directive",
		Prompt:        prompt,
		BaseAPIURL:    o.baseAPIURL,
		ResumeLast:    true,
	})
	if err != nil && !errors.Is(err, runner.ErrIssueBusy) {
		if errors.Is(err, runner.ErrBudgetCap) {
			o.handleBudgetCapDispatchError(ctx, proj, iss, "Directive", err)
		} else {
			log.Printf("orchestrator: directive dispatch %s failed: %v", iss.Key, err)
		}
	}
}

func (o *Orchestrator) handleBudgetCapDispatchError(ctx context.Context, proj store.Project, iss store.Issue, stage string, dispatchErr error) {
	latest, err := o.store.GetIssue(ctx, proj.ID, iss.ID)
	if err != nil {
		return
	}
	reason := strings.TrimPrefix(dispatchErr.Error(), "runner: ")
	if latest.NeedsHuman && latest.HumanReason == reason {
		return
	}
	latest.NeedsHuman = true
	latest.HumanReason = reason
	updated, err := o.store.UpdateIssue(ctx, latest, "")
	if err != nil {
		log.Printf("orchestrator: mark budget cap on %s failed: %v", iss.Key, err)
		return
	}
	if _, cErr := o.store.CreateComment(ctx, store.IssueComment{
		ID:         uuid.NewString(),
		ProjectID:  proj.ID,
		IssueID:    updated.ID,
		AuthorName: "Budget Circuit Breaker",
		AuthorKind: "system",
		Kind:       domain.CommentEscalation,
		Body: fmt.Sprintf(
			"**%s paused — %s.**\n\nRaise this issue's budget in **Development & Cost** (or update Project Settings → **Workflow & Budgets** with *Apply to existing open issues*) to resume.",
			stage, reason,
		),
	}); cErr != nil {
		log.Printf("orchestrator: record budget cap comment %s failed: %v", iss.Key, cErr)
	}
	o.bus.Publish(events.Event{
		Type:      "budget.alert",
		ProjectID: proj.ID,
		EntityID:  updated.ID,
		Payload: map[string]any{
			"issue_key":  updated.Key,
			"cost_usd":   updated.CostUSD,
			"limit_usd":  updated.BudgetUSD,
			"reason":     reason,
		},
	})
	o.bus.Publish(events.Event{Type: "issue.updated", ProjectID: proj.ID, EntityID: updated.ID, Payload: updated})
}

func (o *Orchestrator) reactToIssueUpdate(ctx context.Context, iss store.Issue, finishedRunKind string) {
	proj, err := o.store.GetProjectByKeyOrID(ctx, iss.ProjectID)
	if err != nil || proj.AutonomyMode == domain.AutonomyManual {
		return
	}

	switch iss.Status {
	case domain.StatusInReview:
		// Auto-dispatch independent QA Reviewer!
		// Never immediately re-dispatch QA if a QA review run just exited without changing status
		// or while the issue is waiting on human attention (e.g. budget cap).
		if finishedRunKind == "review" || o.runs.HasActiveIssueRun(iss.ID) || iss.NeedsHuman {
			return
		}
		o.dispatchQAReviewer(ctx, proj, iss)

	case domain.StatusInProgress:
		// Auto-resume Developer after QA rejection (review_rounds > 0) or post-merge heal failure!
		// Guard against infinite loops: if an implement/heal/directive run just finished without
		// moving out of in_progress, do NOT immediately re-dispatch it.
		if finishedRunKind == "implement" || finishedRunKind == "heal" || finishedRunKind == "directive" {
			return
		}
		if o.runs.HasActiveIssueRun(iss.ID) || iss.AssignedAgentID == "" || iss.NeedsHuman {
			return
		}
		if iss.ReviewRounds == 0 && !(iss.HealAttempts > 0 && iss.MergeState == domain.MergeFailed) {
			return
		}
		o.dispatchReworkOrHeal(ctx, proj, iss)

	case domain.StatusDone:
		// Under full_auto, advance any newly unblocked ready todo issues!
		if proj.AutonomyMode == domain.AutonomyFullAuto {
			o.AdvanceUnblockedIssues(ctx, proj.ID)
		}
	}
}

func (o *Orchestrator) dispatchQAReviewer(ctx context.Context, proj store.Project, iss store.Issue) {
	agents, err := o.store.ListAgents(ctx, proj.ID)
	if err != nil {
		return
	}
	var reviewer *store.Agent
	for i := range agents {
		a := &agents[i]
		if !a.Enabled || a.Role != domain.RoleReviewer || a.ID == iss.AssignedAgentID {
			continue
		}
		reviewer = a
		break
	}
	// If no other reviewer is available (e.g. a QA-owned E2E story submitted by
	// the project's sole QA reviewer), fall back to an independent Lead Architect.
	if reviewer == nil {
		for i := range agents {
			a := &agents[i]
			if !a.Enabled || a.Role != domain.RoleLead || a.ID == iss.AssignedAgentID {
				continue
			}
			reviewer = a
			break
		}
	}
	if reviewer == nil {
		return
	}

	// Deduplicate overlapping issue.updated + run.finished triggers so Pre-QA
	// tests and reviewer dispatch never run twice concurrently for the same issue.
	o.mu.Lock()
	if o.preQARunning[iss.ID] {
		o.mu.Unlock()
		return
	}
	o.preQARunning[iss.ID] = true
	o.mu.Unlock()
	defer func() {
		o.mu.Lock()
		delete(o.preQARunning, iss.ID)
		o.mu.Unlock()
	}()

	// Deterministic Pre-QA Verification Gate: run build/test checks inside the
	// worktree BEFORE burning an expensive QA Reviewer LLM run.
	preQANote := ""
	if proj.PreQAGateEnabled {
		checkDir := strings.TrimSpace(iss.WorktreePath)
		if checkDir == "" {
			checkDir = strings.TrimSpace(proj.RootDir)
		}
		if checkDir != "" {
			if info, statErr := os.Stat(checkDir); statErr == nil && info.IsDir() {
				res := vcs.DetectAndRunTests(ctx, checkDir, proj.TestCommand, 2*time.Minute)
				if !res.Skipped && !res.Passed {
					o.handlePreQAGateFailure(ctx, proj, iss, res)
					return
				}
				if !res.Skipped && res.Passed {
					preQANote = fmt.Sprintf("Pre-QA Verification Gate PASSED (%s). Focus your review on logic, security, edge cases, and acceptance criteria.\n\n", res.Duration.Round(time.Millisecond))
					if _, cErr := o.store.CreateComment(ctx, store.IssueComment{
						ID:         uuid.NewString(),
						ProjectID:  proj.ID,
						IssueID:    iss.ID,
						AuthorName: "Pre-QA Verification Gate",
						AuthorKind: "system",
						Kind:       domain.CommentSystem,
						Body:       fmt.Sprintf("✅ Pre-QA Verification Gate passed in %s — dispatching QA reviewer @%s.", res.Duration.Round(time.Millisecond), reviewer.Handle),
					}); cErr != nil {
						log.Printf("orchestrator: record pre-qa pass comment %s: %v", iss.Key, cErr)
					}
					o.bus.Publish(events.Event{Type: "pre_qa.passed", ProjectID: proj.ID, EntityID: iss.ID})
				}
			}
		}
	}

	var b strings.Builder
	if reviewer.SystemPrompt != "" {
		b.WriteString(reviewer.SystemPrompt + "\n\n")
	}
	fmt.Fprintf(&b, "You are conducting an independent QA Review of %s — %s.\n", iss.Key, iss.Title)
	fmt.Fprintf(&b, "Branch: %s | Worktree: %s\n\n", iss.BranchName, iss.WorktreePath)
	if preQANote != "" {
		b.WriteString(preQANote)
	}
	if iss.Description != "" {
		b.WriteString("Issue Description:\n" + iss.Description + "\n\n")
	}
	if len(iss.AcceptanceCriteria) > 0 {
		b.WriteString("Acceptance Criteria:\n")
		for _, ac := range iss.AcceptanceCriteria {
			mark := "[ ]"
			if ac.Done {
				mark = "[x]"
			}
			fmt.Fprintf(&b, "- %s (%s) %s\n", mark, ac.ID, ac.Text)
		}
		b.WriteString("\n")
	}
	if memories, err := o.store.ListEffectiveMemories(ctx, proj.ID, 6); err == nil && len(memories) > 0 {
		b.WriteString("Repository & Global Engineering Lessons (verify compliance):\n")
		for _, m := range memories {
			fmt.Fprintf(&b, "- [%s/%s] %s\n", m.Scope, m.Category, m.Lesson)
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b,
		"1. Inspect the diff against %s and verify every acceptance criterion and policy requirement.\n"+
			"2. Run the automated test suite (%s).\n"+
			"3. Call Cadence MCP tool `cadence_submit_qa_verdict` with issue_key=%s, reviewer_handle=%s, "+
			"verdict=PASS (all criteria are automatically checked off) or verdict=CHANGES_REQUESTED (pass `verified_criteria` with IDs of any passing criteria and concrete file-and-line `feedback` for failing ones). "+
			"If MCP tools are not loaded in your CLI, submit via: `curl -sf -X POST \"$CADENCE_MCP_URL\" -H \"Authorization: Bearer $CADENCE_MCP_TOKEN\" -H \"Content-Type: application/json\" -d '{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/call\",\"params\":{\"name\":\"cadence_submit_qa_verdict\",\"arguments\":{\"issue_key\":\"%s\",\"reviewer_handle\":\"%s\",\"verdict\":\"PASS\",\"feedback\":\"<details>\"}}}'`.",
		proj.DefaultBranch, nonEmptyOr(proj.TestCommand, "project tests"),
		iss.Key, reviewer.Handle, iss.Key, reviewer.Handle,
	)
	prompt := b.String()

	if _, err := o.runs.Dispatch(ctx, runner.DispatchInput{
		ProjectKey: proj.Key,
		IssueKey:   iss.Key,
		AgentID:    reviewer.ID,
		Kind:       "review",
		Prompt:     prompt,
		BaseAPIURL: o.baseAPIURL,
	}); err != nil && !errors.Is(err, runner.ErrIssueBusy) && !errors.Is(err, runner.ErrMaxConcurrent) {
		if errors.Is(err, runner.ErrBudgetCap) {
			o.handleBudgetCapDispatchError(ctx, proj, iss, "QA Review", err)
		} else {
			log.Printf("orchestrator: auto-QA dispatch %s failed: %v", iss.Key, err)
		}
	}
}

func (o *Orchestrator) handlePreQAGateFailure(ctx context.Context, proj store.Project, iss store.Issue, res vcs.TestResult) {
	iss.ReviewRounds++
	commentKind := domain.CommentQAVerdict
	if proj.MaxReworkRounds > 0 && iss.ReviewRounds >= proj.MaxReworkRounds {
		iss.Status = domain.StatusEscalated
		iss.NeedsHuman = true
		iss.HumanReason = fmt.Sprintf("Pre-QA Verification Gate failed after %d rework rounds", iss.ReviewRounds)
		commentKind = domain.CommentEscalation
	} else {
		iss.Status = domain.StatusInProgress
		iss.NeedsHuman = false
		iss.HumanReason = ""
	}
	updated, err := o.store.UpdateIssue(ctx, iss, domain.StatusInReview)
	if err != nil {
		log.Printf("orchestrator: pre-qa update issue %s failed: %v", iss.Key, err)
		return
	}
	outTail := strings.TrimSpace(res.Output)
	if len(outTail) > 2500 {
		outTail = outTail[len(outTail)-2500:]
	}
	body := fmt.Sprintf("❌ **Pre-QA Verification Gate FAILED** (exit code %d, %s) — QA reviewer run skipped to save tokens.\n\n```\n%s\n```",
		res.ExitCode, res.Duration.Round(time.Millisecond), outTail)
	if _, cErr := o.store.CreateComment(ctx, store.IssueComment{
		ID:         uuid.NewString(),
		ProjectID:  proj.ID,
		IssueID:    updated.ID,
		AuthorName: "Pre-QA Verification Gate",
		AuthorKind: "system",
		Kind:       commentKind,
		Body:       body,
	}); cErr != nil {
		log.Printf("orchestrator: pre-qa failure comment %s failed: %v", iss.Key, cErr)
	}
	o.bus.Publish(events.Event{Type: "pre_qa.failed", ProjectID: proj.ID, EntityID: updated.ID, Payload: updated})
	o.bus.Publish(events.Event{Type: "issue.updated", ProjectID: proj.ID, EntityID: updated.ID, Payload: updated})
}

func (o *Orchestrator) dispatchReworkOrHeal(ctx context.Context, proj store.Project, iss store.Issue) {
	// Fetch latest QA verdict or escalation comment so developer sees exact feedback.
	comments, _ := o.store.ListComments(ctx, iss.ID)
	latestFeedback := ""
	for i := len(comments) - 1; i >= 0; i-- {
		if comments[i].Kind == domain.CommentQAVerdict || comments[i].Kind == domain.CommentEscalation {
			latestFeedback = comments[i].Body
			break
		}
	}
	if latestFeedback == "" {
		return
	}

	kind := "implement"
	if iss.MergeState == domain.MergeFailed {
		kind = "heal"
	}
	handle := ""
	if agents, err := o.store.ListAgents(ctx, proj.ID); err == nil {
		for _, a := range agents {
			if a.ID == iss.AssignedAgentID {
				handle = a.Handle
				break
			}
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s (%s) returned for %s (QA rounds: %d, heal attempts: %d).\n\nLatest feedback:\n%s\n\n",
		iss.Key, iss.Title, kind, iss.ReviewRounds, iss.HealAttempts, latestFeedback)
	if memories, err := o.store.ListEffectiveMemories(ctx, proj.ID, 6); err == nil && len(memories) > 0 {
		b.WriteString("Repository Lessons to Apply:\n")
		for _, m := range memories {
			fmt.Fprintf(&b, "- [%s/%s] %s\n", m.Scope, m.Category, m.Lesson)
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b,
		"Address every point, run tests (%s), commit your fixes on branch %s, and call `cadence_submit_for_review` "+
			"(or curl fallback via `$CADENCE_MCP_URL` / `$CADENCE_MCP_TOKEN` with issue_key=%s, agent_handle=%s).",
		nonEmptyOr(proj.TestCommand, "project tests"), iss.BranchName, iss.Key, handle,
	)
	prompt := b.String()

	if _, err := o.runs.Dispatch(ctx, runner.DispatchInput{
		ProjectKey: proj.Key,
		IssueKey:   iss.Key,
		AgentID:    iss.AssignedAgentID,
		Kind:       kind,
		Prompt:     prompt,
		BaseAPIURL: o.baseAPIURL,
		ResumeLast: true,
	}); err != nil && !errors.Is(err, runner.ErrIssueBusy) && !errors.Is(err, runner.ErrMaxConcurrent) {
		if errors.Is(err, runner.ErrBudgetCap) {
			o.handleBudgetCapDispatchError(ctx, proj, iss, "Auto-Rework", err)
		} else {
			log.Printf("orchestrator: auto-rework dispatch %s failed: %v", iss.Key, err)
		}
	}
}

// AdvanceUnblockedIssues finds ready `todo` issues whose `blocks` dependencies
// are all `done`, picks the highest clean-rate eligible developer via
// intelligence.RankAgents, assigns if unassigned, and dispatches up to concurrency cap.
func (o *Orchestrator) AdvanceUnblockedIssues(ctx context.Context, projectID string) int {
	proj, err := o.store.GetProjectByKeyOrID(ctx, projectID)
	if err != nil {
		return 0
	}
	issues, err := o.store.ListIssues(ctx, proj.ID)
	if err != nil {
		return 0
	}
	deps, err := o.store.ListProjectDependencies(ctx, proj.ID)
	if err != nil {
		return 0
	}
	agents, err := o.store.ListAgents(ctx, proj.ID)
	if err != nil {
		return 0
	}
	outcomes, _ := o.store.ListStoryOutcomes(ctx, proj.ID)
	report := intelligence.BuildReport(outcomes)

	statusByID := make(map[string]domain.IssueStatus, len(issues))
	for _, iss := range issues {
		statusByID[iss.ID] = iss.Status
	}

	// Build blocker map: issueID -> has any unfinished blocker.
	blocked := make(map[string]bool)
	for _, d := range deps {
		if d.LinkType != "blocks" {
			continue
		}
		if statusByID[d.DependsOnIssueID] != domain.StatusDone {
			blocked[d.IssueID] = true
		}
	}

	var devs []store.Agent
	for _, a := range agents {
		if a.Enabled && (a.Role == domain.RoleDeveloper || a.Role == domain.RoleLead) {
			devs = append(devs, a)
		}
	}

	dispatched := 0
	for _, iss := range issues {
		if iss.Status != domain.StatusTodo || !iss.Ready || blocked[iss.ID] || o.runs.HasActiveIssueRun(iss.ID) {
			continue
		}
		agentID := iss.AssignedAgentID
		if agentID == "" && len(devs) > 0 {
			// Filter by matching discipline first, then rank by observed clean rate!
			var matched []store.Agent
			for _, d := range devs {
				if d.Discipline == iss.Discipline {
					matched = append(matched, d)
				}
			}
			pool := matched
			if len(pool) == 0 {
				pool = devs
			}
			ranked := intelligence.RankAgents(pool, string(iss.Discipline), report)
			agentID = ranked[0].ID
			iss.AssignedAgentID = agentID
			iss.AssignedBy = "auto"
			_, _ = o.store.UpdateIssue(ctx, iss, "")
		}
		if agentID == "" {
			continue
		}
		_, err := o.runs.Dispatch(ctx, runner.DispatchInput{
			ProjectKey: proj.Key,
			IssueKey:   iss.Key,
			AgentID:    agentID,
			Kind:       "implement",
			BaseAPIURL: o.baseAPIURL,
		})
		if errors.Is(err, runner.ErrMaxConcurrent) {
			break
		}
		if err == nil {
			dispatched++
		}
	}
	return dispatched
}

// CheckStalledRuns cancels and escalates any active run whose heartbeat is
// older than stallTimeout.
func (o *Orchestrator) CheckStalledRuns(ctx context.Context) int {
	running, err := o.store.ListRunningAgentRuns(ctx, "")
	if err != nil {
		return 0
	}
	cutoff := time.Now().UTC().Add(-o.stallTimeout)
	stalled := 0
	for _, r := range running {
		hb, err := time.Parse(time.RFC3339Nano, r.HeartbeatAt)
		if err != nil {
			continue
		}
		if hb.Before(cutoff) {
			_ = o.runs.Cancel(r.ID)
			_ = o.store.FinishAgentRun(ctx, r.ID, "timed_out", 1, "heartbeat stall timeout exceeded", r.CLISessionID, r.TokensIn, r.TokensOut, r.CacheReadTokens, r.CostUSD)
			if iss, err := o.store.GetIssue(ctx, r.ProjectID, r.IssueID); err == nil {
				iss.Status = domain.StatusEscalated
				iss.NeedsHuman = true
				iss.HumanReason = fmt.Sprintf("Agent run stalled (no heartbeat for %s)", o.stallTimeout)
				_, _ = o.store.UpdateIssue(ctx, iss, "")
				o.bus.Publish(events.Event{Type: "issue.updated", ProjectID: r.ProjectID, EntityID: iss.ID, Payload: iss})
			}
			stalled++
		}
	}
	return stalled
}

// DecomposeEpic dispatches the project's Lead Architect agent (briefed with
// ShapeDigest friction notes and existing memories) to break an Epic into
// ranked, dependency-linked vertical stories via Cadence MCP tools.
func (o *Orchestrator) DecomposeEpic(ctx context.Context, projKeyOrID, epicID string) (string, error) {
	proj, err := o.store.GetProjectByKeyOrID(ctx, projKeyOrID)
	if err != nil {
		return "", err
	}
	epics, err := o.store.ListEpics(ctx, proj.ID, proj.Key)
	if err != nil {
		return "", err
	}
	var ep *store.Epic
	for i := range epics {
		if epics[i].ID == epicID {
			ep = &epics[i]
			break
		}
	}
	if ep == nil {
		return "", store.ErrNotFound
	}

	o.mu.Lock()
	if o.decomposing[ep.ID] {
		o.mu.Unlock()
		return "", errors.New("orchestrator: epic decomposition already in progress")
	}
	o.decomposing[ep.ID] = true
	o.mu.Unlock()

	agents, err := o.store.ListAgents(ctx, proj.ID)
	if err != nil {
		o.clearDecomposing(ep.ID)
		return "", err
	}
	var lead *store.Agent
	for i := range agents {
		if agents[i].Enabled && agents[i].Role == domain.RoleLead {
			lead = &agents[i]
			break
		}
	}
	if lead == nil {
		for i := range agents {
			if agents[i].Enabled {
				lead = &agents[i]
				break
			}
		}
	}
	if lead == nil {
		o.clearDecomposing(ep.ID)
		return "", errors.New("orchestrator: no enabled agent available for epic decomposition")
	}

	outcomes, _ := o.store.ListStoryOutcomes(ctx, proj.ID)
	report := intelligence.BuildReport(outcomes)
	memories, _ := o.store.ListEffectiveMemories(ctx, proj.ID, 10)

	var b strings.Builder
	if lead.SystemPrompt != "" {
		b.WriteString(lead.SystemPrompt + "\n\n")
	}
	fmt.Fprintf(&b, "Decompose Epic %s (%s) in project %s (%s) into small, vertical, testable stories.\n", ep.Key, ep.Title, proj.Name, proj.Key)
	fmt.Fprintf(&b, "Epic ID: %s\nDescription:\n%s\n\n", ep.ID, ep.Description)

	// Phase 4 Fleet Intelligence: brief Lead on observed story-shape friction!
	var friction []string
	for _, s := range report.ByShape {
		if s.FrictionNote != "" {
			friction = append(friction, fmt.Sprintf("- Shape %q: %s", s.ShapeKey, s.FrictionNote))
		}
	}
	if len(friction) > 0 {
		b.WriteString("Observed Historical Friction (avoid high-friction shapes):\n")
		b.WriteString(strings.Join(friction, "\n") + "\n\n")
	}
	if len(memories) > 0 {
		b.WriteString("Repository Lessons:\n")
		for _, m := range memories {
			fmt.Fprintf(&b, "- [%s] %s\n", m.Category, m.Lesson)
		}
		b.WriteString("\n")
	}
	b.WriteString("Instructions:\n")
	b.WriteString("1. You are operating inside CADENCE (NOT Shepherd or Jira). Use ONLY Cadence MCP tools — ignore any legacy repo docs mentioning Shepherd.\n")
	b.WriteString("2. Call `cadence_create_issue` with epic_id=" + ep.ID + " for each story (set explicit discipline, priority, story_points, and clear acceptance_criteria).\n")
	b.WriteString("3. Call `cadence_add_dependency` for any prerequisite edges between stories.\n")
	b.WriteString("4. Keep each story small and single-area whenever possible.\n")
	b.WriteString("5. If MCP tools are not loaded in your CLI, invoke them via: `curl -sf -X POST \"$CADENCE_MCP_URL\" -H \"Authorization: Bearer $CADENCE_MCP_TOKEN\" -H \"Content-Type: application/json\" -d '{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/call\",\"params\":{\"name\":\"cadence_create_issue\",\"arguments\":{...}}}'`.\n")

	o.mu.Lock()
	ensureMCP := o.ensureMCP
	o.mu.Unlock()
	if ensureMCP != nil {
		if mErr := ensureMCP(ctx, proj.Key); mErr != nil {
			log.Printf("orchestrator: ensure MCP config for %s warning: %v", proj.Key, mErr)
		}
	}

	var mcpCfg, toolsBinDir string
	var extraBinDirs, extraEnv []string
	if o.runs != nil {
		mcpCfg, toolsBinDir, extraBinDirs, extraEnv = o.runs.PrepareRunEnv(ctx, proj, *lead, proj.RootDir, o.baseAPIURL)
	} else if proj.RootDir != "" {
		if _, err := os.Stat(filepath.Join(proj.RootDir, ".mcp.json")); err == nil {
			mcpCfg = filepath.Join(proj.RootDir, ".mcp.json")
		}
	}

	handle, err := o.execRunner.Start(context.Background(), runner.RunRequest{
		ProjectID:     proj.ID,
		ProjectKey:    proj.Key,
		AgentID:       lead.ID,
		AgentHandle:   lead.Handle,
		Provider:      lead.Provider,
		Model:         lead.Model,
		CLICommand:    lead.CLICommand,
		WorkDir:       proj.RootDir,
		Prompt:        b.String(),
		MCPConfigPath: mcpCfg,
		ToolsBinDir:   toolsBinDir,
		ExtraBinDirs:  extraBinDirs,
		ExtraEnv:      extraEnv,
		Timeout:       10 * time.Minute,
	})
	if err != nil {
		o.clearDecomposing(ep.ID)
		return "", err
	}

	startedAt := time.Now().UTC().Format(time.RFC3339)
	runState := &EpicDecomposeRun{
		EpicID:      ep.ID,
		EpicKey:     ep.Key,
		EpicTitle:   ep.Title,
		ProjectID:   proj.ID,
		AgentName:   lead.Name,
		AgentHandle: lead.Handle,
		Provider:    lead.Provider,
		Model:       lead.Model,
		Status:      "running",
		StartedAt:   startedAt,
		Events:      make([]LiveStreamItem, 0, 32),
	}
	o.mu.Lock()
	o.decomposeRuns[ep.ID] = runState
	o.decomposeHandle[ep.ID] = handle
	o.mu.Unlock()

	log.Printf("orchestrator: epic decomposition started for %s/%s via %s (%s)", proj.Key, ep.Key, lead.Name, lead.Provider)
	o.bus.Publish(events.Event{
		Type:      "epic.decompose.started",
		ProjectID: proj.ID,
		EntityID:  ep.ID,
		Payload:   map[string]string{"epic_key": ep.Key, "agent": lead.Name},
	})

	go func() {
		defer o.clearDecomposing(ep.ID)
		var lastErr string
		seq := 0
		for ev := range handle.Events() {
			if ev.Kind == "error" && strings.TrimSpace(ev.Text) != "" {
				lastErr = strings.TrimSpace(ev.Text)
			}
			seq++
			item := LiveStreamItem{
				Seq:       seq,
				Kind:      ev.Kind,
				Text:      ev.Text,
				ToolName:  ev.ToolName,
				ToolInput: ev.ToolInput,
				Timestamp: time.Now().UTC().Format(time.RFC3339),
			}
			o.mu.Lock()
			if cur := o.decomposeRuns[ep.ID]; cur != nil {
				if ev.TokensIn > 0 {
					cur.TokensIn += ev.TokensIn
				}
				if ev.TokensOut > 0 {
					cur.TokensOut += ev.TokensOut
				}
				if ev.CacheReadTokens > 0 {
					cur.CacheReadTokens += ev.CacheReadTokens
				}
				if ev.CostUSD > 0 {
					cur.CostUSD = ev.CostUSD
				}
				if ev.Kind != "usage" {
					cur.Events = append(cur.Events, item)
					if len(cur.Events) > 150 {
						cur.Events = cur.Events[len(cur.Events)-150:]
					}
				}
			}
			o.mu.Unlock()

			o.bus.Publish(events.Event{
				Type:      "epic.decompose.event",
				ProjectID: proj.ID,
				EntityID:  ep.ID,
				Payload:   map[string]any{"epic_key": ep.Key, "event": item},
			})
		}
		res := handle.Wait()
		errMsg := strings.TrimSpace(res.ErrorSummary)
		if errMsg == "" && res.ExitCode != 0 {
			errMsg = lastErr
		}
		status := "succeeded"
		if res.Canceled {
			status = "canceled"
		} else if res.TimedOut || res.ExitCode != 0 {
			status = "failed"
		}

		o.mu.Lock()
		if cur := o.decomposeRuns[ep.ID]; cur != nil {
			cur.Status = status
			cur.ExitCode = res.ExitCode
			cur.Error = errMsg
			cur.FinishedAt = time.Now().UTC().Format(time.RFC3339)
			if res.TokensIn > cur.TokensIn {
				cur.TokensIn = res.TokensIn
			}
			if res.TokensOut > cur.TokensOut {
				cur.TokensOut = res.TokensOut
			}
			if res.CacheReadTokens > cur.CacheReadTokens {
				cur.CacheReadTokens = res.CacheReadTokens
			}
			if res.CostUSD > cur.CostUSD {
				cur.CostUSD = res.CostUSD
			}
		}
		delete(o.decomposeHandle, ep.ID)
		o.mu.Unlock()

		if status == "failed" {
			log.Printf("orchestrator: epic decomposition finished for %s/%s with status=%s exit=%d err=%s", proj.Key, ep.Key, status, res.ExitCode, errMsg)
		} else {
			log.Printf("orchestrator: epic decomposition finished for %s/%s with status=%s", proj.Key, ep.Key, status)
		}
		o.bus.Publish(events.Event{
			Type:      "epic.decompose.finished",
			ProjectID: proj.ID,
			EntityID:  ep.ID,
			Payload:   map[string]any{"epic_key": ep.Key, "agent": lead.Name, "status": status, "exit_code": res.ExitCode, "error": errMsg},
		})
	}()

	return lead.Name, nil
}

// RefineIssueSpec dispatches the project's Lead Architect read-only against the
// repository to populate concrete Acceptance Criteria, target files, edge cases,
// and story points via cadence_refine_issue before a developer starts coding.
func (o *Orchestrator) RefineIssueSpec(ctx context.Context, projKeyOrID, issueKey string) (string, error) {
	proj, err := o.store.GetProjectByKeyOrID(ctx, projKeyOrID)
	if err != nil {
		return "", err
	}
	iss, err := o.store.GetIssue(ctx, proj.ID, issueKey)
	if err != nil {
		return "", err
	}
	if o.runs.HasActiveIssueRun(iss.ID) {
		return "", runner.ErrIssueBusy
	}

	agents, err := o.store.ListAgents(ctx, proj.ID)
	if err != nil {
		return "", err
	}
	var lead *store.Agent
	for i := range agents {
		if agents[i].Enabled && agents[i].Role == domain.RoleLead {
			lead = &agents[i]
			break
		}
	}
	if lead == nil {
		for i := range agents {
			if agents[i].Enabled && agents[i].Role == domain.RoleDeveloper {
				lead = &agents[i]
				break
			}
		}
	}
	if lead == nil {
		return "", errors.New("no enabled Lead Architect or Developer agent available to refine spec")
	}

	var b strings.Builder
	if lead.SystemPrompt != "" {
		b.WriteString(lead.SystemPrompt + "\n\n")
	}
	fmt.Fprintf(&b, "You are performing a READ-ONLY Repository-Aware Spec Refinement for %s — %s.\n\n", iss.Key, iss.Title)
	if strings.TrimSpace(iss.Description) != "" {
		b.WriteString("Current Rough Description:\n" + iss.Description + "\n\n")
	}
	if memories, err := o.store.ListEffectiveMemories(ctx, proj.ID, 6); err == nil && len(memories) > 0 {
		b.WriteString("Relevant Engineering Lessons:\n")
		for _, m := range memories {
			fmt.Fprintf(&b, "- [%s/%s] %s\n", m.Scope, m.Category, m.Lesson)
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b,
		"Instructions (DO NOT modify repository source files):\n"+
			"1. Inspect the relevant packages, interfaces, and tests in this repository.\n"+
			"2. Draft a crisp engineering specification naming exact files/symbols to touch, edge cases, and test strategy.\n"+
			"3. Create 3-6 concrete, verifiable Acceptance Criteria.\n"+
			"4. Call Cadence MCP tool `cadence_refine_issue` with issue_key=%q, description, acceptance_criteria, story_points, and discipline.\n"+
			"5. Post a brief summary comment via `cadence_post_comment` explaining the refined scope.\n",
		iss.Key,
	)

	o.mu.Lock()
	ensureMCP := o.ensureMCP
	o.mu.Unlock()
	if ensureMCP != nil {
		if mErr := ensureMCP(ctx, proj.Key); mErr != nil {
			log.Printf("orchestrator: ensure MCP config for %s warning: %v", proj.Key, mErr)
		}
	}

	workDir := strings.TrimSpace(proj.RootDir)
	if _, err := o.runs.Dispatch(ctx, runner.DispatchInput{
		ProjectKey:      proj.Key,
		IssueKey:        iss.Key,
		AgentID:         lead.ID,
		Kind:            "plan",
		Prompt:          b.String(),
		BaseAPIURL:      o.baseAPIURL,
		WorkDirOverride: workDir,
	}); err != nil {
		return "", err
	}
	return lead.Name, nil
}

// ListEpicDecomposeRuns returns snapshots of active and recent Epic
// decompositions for a project (deep-copied for thread safety).
func (o *Orchestrator) ListEpicDecomposeRuns(projectID string) []EpicDecomposeRun {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make([]EpicDecomposeRun, 0)
	for _, r := range o.decomposeRuns {
		if r.ProjectID != projectID {
			continue
		}
		cp := *r
		cp.Events = append([]LiveStreamItem(nil), r.Events...)
		out = append(out, cp)
	}
	// Running runs first, then newest started_at descending.
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			iRun := out[i].Status == "running"
			jRun := out[j].Status == "running"
			if (!iRun && jRun) || (iRun == jRun && out[j].StartedAt > out[i].StartedAt) {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

// CancelEpicDecompose cancels an in-flight Epic decomposition via its OS process group.
func (o *Orchestrator) CancelEpicDecompose(epicID string) error {
	o.mu.Lock()
	h, ok := o.decomposeHandle[epicID]
	o.mu.Unlock()
	if !ok || h == nil {
		return errors.New("orchestrator: no active decomposition for this epic")
	}
	return h.Cancel()
}

func (o *Orchestrator) clearDecomposing(epicID string) {
	o.mu.Lock()
	delete(o.decomposing, epicID)
	delete(o.decomposeHandle, epicID)
	o.mu.Unlock()
}

func nonEmptyOr(v, fallback string) string {
	if strings.TrimSpace(v) != "" {
		return v
	}
	return fallback
}
