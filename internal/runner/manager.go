package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/fabianrwx/cadence/internal/broker"
	"github.com/fabianrwx/cadence/internal/domain"
	"github.com/fabianrwx/cadence/internal/events"
	"github.com/fabianrwx/cadence/internal/hostallow"
	"github.com/fabianrwx/cadence/internal/mcp"
	"github.com/fabianrwx/cadence/internal/secret"
	"github.com/fabianrwx/cadence/internal/store"
	"github.com/fabianrwx/cadence/internal/vcs"
)

var (
	ErrMaxConcurrent = errors.New("runner: project max concurrent runs reached")
	ErrBudgetCap     = errors.New("runner: budget cap reached")
	ErrRunNotActive  = errors.New("runner: run is not currently active")
	ErrIssueBusy     = errors.New("runner: issue already has an active run")
)

// DispatchInput requests launching an agent on an issue (or epic decomposition
// when IssueKey is empty and WorkDirOverride + Prompt are supplied).
type DispatchInput struct {
	ProjectKey      string
	IssueKey        string
	AgentID         string // optional; falls back to issue.AssignedAgentID
	ExistingRunID   string // optional; transitions a queued directive run to running instead of inserting a duplicate
	Kind            string // "implement" | "review" | "heal" | "directive" | "plan"
	Prompt          string // optional custom directive; otherwise built from issue spec
	BaseAPIURL      string // loopback URL passed to agent env for MCP/broker callbacks
	WorkDirOverride string // used for epic-level planning runs
	ResumeLast      bool
}

// Manager coordinates active headless agent subprocesses, enforces per-project
// concurrency limits and real USD budget circuit breakers, mints per-run Git
// broker capabilities, persists structured RunEvents, and broadcasts SSE updates.
type Manager struct {
	store    *store.Store
	bus      *events.Bus
	runner   Runner
	broker   *broker.Broker
	toolsDir string
	miseDir  string
	encKey   []byte

	mu        sync.Mutex
	active    map[string]RunHandle // runID -> handle
	byIssue   map[string]string    // issueID -> active runID
	byProj    map[string]int       // projectID -> active count
	timeout   time.Duration
}

func NewManager(st *store.Store, bus *events.Bus, r Runner) *Manager {
	if r == nil {
		r = NewLocalExecRunner()
	}
	return &Manager{
		store:   st,
		bus:     bus,
		runner:  r,
		active:  make(map[string]RunHandle),
		byIssue: make(map[string]string),
		byProj:  make(map[string]int),
		timeout: 30 * time.Minute,
	}
}

// SetBroker attaches the capability-scoped Git credential broker so Dispatch
// mints per-run CADENCE_GIT_CAPABILITY tokens automatically for private repos.
func (m *Manager) SetBroker(b *broker.Broker) {
	m.mu.Lock()
	m.broker = b
	m.mu.Unlock()
}

// SetToolsDir configures the persistent managed tools directory (<data-dir>/tools)
// whose node_modules/.bin is prepended to agent subprocess PATHs.
func (m *Manager) SetToolsDir(dir string) {
	m.mu.Lock()
	m.toolsDir = strings.TrimSpace(dir)
	m.mu.Unlock()
}

// SetMiseDir configures the persistent mise directory (<data-dir>/mise) whose
// shims directory is prepended to agent subprocess PATHs so installed language
// toolchains (go, python, rust, bun, java, etc.) are immediately usable.
func (m *Manager) SetMiseDir(dir string) {
	m.mu.Lock()
	m.miseDir = strings.TrimSpace(dir)
	m.mu.Unlock()
}

// SetEncryptionKey configures the AES-256-GCM key used to decrypt optional
// provider API keys stored in provider_credentials (injected only into matching
// provider runs when not already set in the container environment).
func (m *Manager) SetEncryptionKey(key []byte) {
	m.mu.Lock()
	m.encKey = key
	m.mu.Unlock()
}

// HasActiveIssueRun reports whether issueID currently has a live agent process.
func (m *Manager) HasActiveIssueRun(issueID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.byIssue[issueID]
	return ok
}

// ActiveRunIDs returns currently executing run IDs.
func (m *Manager) ActiveRunIDs() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.active))
	for id := range m.active {
		out = append(out, id)
	}
	return out
}

// CancelAll terminates all active agent subprocess groups cleanly (called on daemon SIGTERM).
func (m *Manager) CancelAll() {
	m.mu.Lock()
	handles := make([]RunHandle, 0, len(m.active))
	for _, h := range m.active {
		handles = append(handles, h)
	}
	m.mu.Unlock()
	for _, h := range handles {
		_ = h.Cancel()
	}
}

// Dispatch starts a structured agent run inside the issue's isolated worktree
// (provisioning the worktree automatically when project.RootDir is a Git repo).
func (m *Manager) Dispatch(ctx context.Context, in DispatchInput) (store.AgentRun, error) {
	proj, err := m.store.GetProjectByKeyOrID(ctx, in.ProjectKey)
	if err != nil {
		return store.AgentRun{}, err
	}
	iss, err := m.store.GetIssue(ctx, proj.ID, in.IssueKey)
	if err != nil {
		return store.AgentRun{}, err
	}

	// Enforce issue & project USD budget caps BEFORE launching.
	if iss.BudgetUSD > 0 && iss.CostUSD >= iss.BudgetUSD {
		return store.AgentRun{}, fmt.Errorf("%w: issue %s spent $%.2f / $%.2f", ErrBudgetCap, iss.Key, iss.CostUSD, iss.BudgetUSD)
	}
	projSpend, err := m.store.SumProjectSpendUSD(ctx, proj.ID)
	if err == nil && proj.BudgetLimitUSD > 0 && projSpend >= proj.BudgetLimitUSD {
		return store.AgentRun{}, fmt.Errorf("%w: project %s spent $%.2f / $%.2f", ErrBudgetCap, proj.Key, projSpend, proj.BudgetLimitUSD)
	}

	agentID := in.AgentID
	if agentID == "" {
		agentID = iss.AssignedAgentID
	}
	if agentID == "" {
		return store.AgentRun{}, errors.New("runner: no agent assigned to issue")
	}
	agents, err := m.store.ListAgents(ctx, proj.ID)
	if err != nil {
		return store.AgentRun{}, err
	}
	var ag *store.Agent
	for i := range agents {
		if agents[i].ID == agentID {
			ag = &agents[i]
			break
		}
	}
	if ag == nil {
		return store.AgentRun{}, store.ErrNotFound
	}
	if !ag.Enabled {
		return store.AgentRun{}, fmt.Errorf("runner: agent @%s is disabled", ag.Handle)
	}

	// Concurrency & single-active-run-per-issue guard.
	m.mu.Lock()
	if _, busy := m.byIssue[iss.ID]; busy {
		m.mu.Unlock()
		return store.AgentRun{}, fmt.Errorf("%w: %s", ErrIssueBusy, iss.Key)
	}
	if proj.MaxConcurrentRuns > 0 && m.byProj[proj.ID] >= proj.MaxConcurrentRuns {
		m.mu.Unlock()
		return store.AgentRun{}, fmt.Errorf("%w (%d/%d)", ErrMaxConcurrent, m.byProj[proj.ID], proj.MaxConcurrentRuns)
	}
	m.byProj[proj.ID]++
	m.byIssue[iss.ID] = "starting"
	credBroker := m.broker
	m.mu.Unlock()

	releaseSlot := func() {
		m.mu.Lock()
		delete(m.byIssue, iss.ID)
		m.byProj[proj.ID]--
		if m.byProj[proj.ID] <= 0 {
			delete(m.byProj, proj.ID)
		}
		m.mu.Unlock()
	}

	// Provision isolated Git worktree if project.RootDir is a real Git repo.
	workDir := iss.WorktreePath
	if proj.RootDir != "" {
		if _, gitErr := vcs.HeadSHA(ctx, proj.RootDir); gitErr == nil {
			if workDir == "" {
				workDir = filepath.Join(proj.RootDir, ".worktrees", fmt.Sprintf("issue-%s", strings.ToLower(iss.Key)))
			}
			baseBranch := proj.DefaultBranch
			if iss.EpicID != "" {
				if epics, eErr := m.store.ListEpics(ctx, proj.ID, proj.Key); eErr == nil {
					for _, ep := range epics {
						if ep.ID == iss.EpicID && ep.IntegrationBranch != "" {
							// Ensure epic branch exists off default branch first.
							if _, refErr := vcs.RunGit(ctx, proj.RootDir, "rev-parse", "--verify", "refs/heads/"+ep.IntegrationBranch); refErr != nil {
								_, _ = vcs.RunGit(ctx, proj.RootDir, "branch", ep.IntegrationBranch, proj.DefaultBranch)
							}
							baseBranch = ep.IntegrationBranch
							break
						}
					}
				}
			}
			if err := vcs.EnsureWorktree(ctx, proj.RootDir, workDir, iss.BranchName, baseBranch); err != nil {
				releaseSlot()
				return store.AgentRun{}, fmt.Errorf("runner: provision worktree: %w", err)
			}
			if iss.WorktreePath != workDir {
				iss.WorktreePath = workDir
				_, _ = m.store.UpdateIssue(ctx, iss, "")
			}
		} else if workDir == "" {
			workDir = proj.RootDir
		}
	}

	kind := in.Kind
	if kind == "" {
		kind = "implement"
	}

	// Optionally resume previous CLI session on this issue for rework / directives
	// (only when the provider matches so switching providers never replays foreign session IDs).
	var resumeID string
	if in.ResumeLast {
		if prevRuns, err := m.store.ListRunsByIssue(ctx, iss.ID); err == nil {
			for _, pr := range prevRuns {
				if pr.AgentID == ag.ID && strings.EqualFold(pr.Provider, ag.Provider) && pr.CLISessionID != "" {
					resumeID = pr.CLISessionID
					break
				}
			}
		}
	}

	prompt := strings.TrimSpace(in.Prompt)
	if prompt == "" {
		memories, _ := m.store.ListEffectiveMemories(ctx, proj.ID, 8)
		prompt = buildIssuePrompt(proj, iss, *ag, kind, memories)
	}

	runID := in.ExistingRunID
	var runRec store.AgentRun
	if runID != "" {
		if err := m.store.StartQueuedAgentRun(ctx, runID, workDir, resumeID); err == nil {
			runRec = store.AgentRun{
				ID:            runID,
				ProjectID:     proj.ID,
				IssueID:       iss.ID,
				AgentID:       ag.ID,
				AgentName:     ag.Name,
				Kind:          kind,
				Status:        "running",
				Provider:      ag.Provider,
				Model:         ag.Model,
				CLISessionID:  resumeID,
				WorktreePath:  workDir,
				PromptSummary: truncate(prompt, 300),
			}
		} else {
			runID = ""
		}
	}
	if runID == "" {
		runID = uuid.NewString()
		runRec, err = m.store.CreateAgentRun(ctx, store.AgentRun{
			ID:            runID,
			ProjectID:     proj.ID,
			IssueID:       iss.ID,
			AgentID:       ag.ID,
			AgentName:     ag.Name,
			Kind:          kind,
			Status:        "running",
			Provider:      ag.Provider,
			Model:         ag.Model,
			CLISessionID:  resumeID,
			WorktreePath:  workDir,
			PromptSummary: truncate(prompt, 300),
		})
		if err != nil {
			releaseSlot()
			return store.AgentRun{}, err
		}
	}

	mcpCfg, toolsBinDir, extraBinDirs, extraEnv := m.PrepareRunEnv(ctx, proj, *ag, workDir, in.BaseAPIURL)
	extraEnv = append(extraEnv,
		"CADENCE_ISSUE_KEY="+iss.Key,
		"CADENCE_RUN_ID="+runID,
	)

	// Mint per-run capability-scoped Git credential token when repo has stored credentials.
	if credBroker != nil && proj.HasGitCredential && proj.RepoURL != "" && in.BaseAPIURL != "" {
		if host := hostallow.HostFromRepoURL(proj.RepoURL); host != "" && hostallow.Contains(proj.AllowedHosts, host) {
			if capTok, capErr := credBroker.Mint(proj.ID, iss.ID, ag.Handle, host, broker.DefaultTTL, broker.DefaultMaxUses); capErr == nil {
				extraEnv = append(extraEnv, "CADENCE_GIT_CAPABILITY="+capTok)
				if proj.RootDir != "" {
					brokerURL := strings.TrimRight(in.BaseAPIURL, "/") + "/internal/git-credential"
					_ = vcs.ConfigureCredentialHelper(ctx, proj.RootDir, proj.RepoURL, brokerURL, mcp.CadenceCommand(), proj.AllowedHosts)
				}
			}
		}
	}

	handle, err := m.runner.Start(context.Background(), RunRequest{
		RunID:         runID,
		ProjectID:     proj.ID,
		ProjectKey:    proj.Key,
		IssueID:       iss.ID,
		IssueKey:      iss.Key,
		AgentID:       ag.ID,
		AgentHandle:   ag.Handle,
		Provider:      ag.Provider,
		Model:         ag.Model,
		CLICommand:    ag.CLICommand,
		WorkDir:       workDir,
		Prompt:        prompt,
		ResumeID:      resumeID,
		MCPConfigPath: mcpCfg,
		ToolsBinDir:   toolsBinDir,
		ExtraBinDirs:  extraBinDirs,
		ExtraEnv:      extraEnv,
		Timeout:       m.timeout,
	})
	if err != nil {
		releaseSlot()
		_ = m.store.FinishAgentRun(ctx, runID, "failed", 1, err.Error(), resumeID, 0, 0, 0, 0)
		return store.AgentRun{}, err
	}

	m.mu.Lock()
	m.active[runID] = handle
	m.byIssue[iss.ID] = runID
	m.mu.Unlock()

	// Mark agent working + move issue to in_progress if starting from backlog/todo.
	ag.Status = "working"
	_, _ = m.store.UpdateAgent(ctx, *ag)
	if kind == "implement" && (iss.Status == domain.StatusBacklog || iss.Status == domain.StatusTodo) {
		iss.Status = domain.StatusInProgress
		_, _ = m.store.UpdateIssue(ctx, iss, "")
	}

	m.bus.Publish(events.Event{Type: "run.started", ProjectID: proj.ID, EntityID: runID, Payload: runRec})
	m.bus.Publish(events.Event{Type: "issue.updated", ProjectID: proj.ID, EntityID: iss.ID, Payload: iss})

	go m.supervise(proj, iss, *ag, runRec, handle, releaseSlot)
	return runRec, nil
}

// PrepareRunEnv constructs the shared agent runtime environment (MCP config,
// Gemini .gemini/settings.json, scoped vault provider API keys, managed tools
// & mise shim PATHs, and per-agent Git author identity) so both issue runs and
// Lead Architect epic decompositions share identical security and runtime wiring.
func (m *Manager) PrepareRunEnv(ctx context.Context, proj store.Project, ag store.Agent, workDir, baseAPIURL string) (mcpCfg, toolsBinDir string, extraBinDirs, extraEnv []string) {
	extraEnv = []string{
		"CADENCE_PROJECT_KEY=" + proj.Key,
		"CADENCE_AGENT_HANDLE=" + ag.Handle,
	}
	if baseAPIURL != "" {
		extraEnv = append(extraEnv, "CADENCE_API_URL="+baseAPIURL)
	}

	// Ensure git commit works inside fresh containers without manual git config,
	// and attribute commits cleanly to the agent that authored them.
	authorName := strings.TrimSpace(ag.Name)
	if authorName == "" {
		authorName = "Cadence Agent"
	}
	authorHandle := strings.TrimSpace(strings.TrimPrefix(ag.Handle, "@"))
	if authorHandle == "" {
		authorHandle = "agent"
	}
	if strings.TrimSpace(os.Getenv("GIT_AUTHOR_NAME")) == "" {
		extraEnv = append(extraEnv, "GIT_AUTHOR_NAME="+authorName)
	}
	if strings.TrimSpace(os.Getenv("GIT_AUTHOR_EMAIL")) == "" {
		extraEnv = append(extraEnv, "GIT_AUTHOR_EMAIL="+authorHandle+"@cadence.local")
	}
	if strings.TrimSpace(os.Getenv("GIT_COMMITTER_NAME")) == "" {
		extraEnv = append(extraEnv, "GIT_COMMITTER_NAME=Cadence")
	}
	if strings.TrimSpace(os.Getenv("GIT_COMMITTER_EMAIL")) == "" {
		extraEnv = append(extraEnv, "GIT_COMMITTER_EMAIL=cadence@cadence.local")
	}

	m.mu.Lock()
	toolsDir := m.toolsDir
	miseDir := m.miseDir
	encKey := m.encKey
	m.mu.Unlock()

	var mcpURL, mcpToken string
	mcpDir := filepath.Join(os.TempDir(), "cadence-mcp")
	if toolsDir != "" {
		mcpDir = filepath.Join(filepath.Dir(toolsDir), "mcp")
	}
	isoPath := mcp.IsolatedMCPConfigPath(mcpDir, proj.Key)
	// Prefer Cadence's isolated MCP config outside the repo (works cleanly even
	// when the repo tracks a legacy .mcp.json in Git that we refuse to dirty).
	if isoPath != "" {
		if raw, err := os.ReadFile(isoPath); err == nil {
			mcpURL, mcpToken = extractCadenceMCPFromConfig(raw)
			if mcpURL != "" && mcpToken != "" {
				mcpCfg = isoPath
			}
		}
	}
	if (mcpURL == "" || mcpToken == "") && proj.RootDir != "" {
		candidate := filepath.Join(proj.RootDir, ".mcp.json")
		if raw, err := os.ReadFile(candidate); err == nil {
			mcpURL, mcpToken = extractCadenceMCPFromConfig(raw)
			if mcpURL != "" && mcpToken != "" {
				if isolated, wErr := mcp.WriteIsolatedCadenceMCPConfig(mcpDir, proj.Key, mcpURL, mcpToken); wErr == nil && isolated != "" {
					mcpCfg = isolated
				} else {
					mcpCfg = candidate
				}
			}
		}
	}
	if mcpURL != "" && mcpToken != "" {
		extraEnv = append(extraEnv, "CADENCE_MCP_URL="+mcpURL, "CADENCE_MCP_TOKEN="+mcpToken)
	}
	if strings.EqualFold(ag.Provider, "gemini") {
		extraEnv = append(extraEnv, "GEMINI_CLI_TRUST_WORKSPACE=true")
		if mcpURL != "" && mcpToken != "" && workDir != "" {
			_ = ensureGeminiMCPSettings(ctx, proj.RootDir, workDir, mcpURL, mcpToken)
		}
	}

	// Inject decrypted vault API keys ONLY for this agent's provider when the
	// container environment does not already provide the env var.
	if len(encKey) == 32 {
		for _, envVar := range ProviderEnvVars(ag.Provider) {
			if strings.TrimSpace(os.Getenv(envVar)) != "" {
				continue
			}
			if cred, credErr := m.store.GetProviderCredential(ctx, envVar); credErr == nil && cred.CredentialEncrypted != "" {
				if pt, decErr := secret.Decrypt(cred.CredentialEncrypted, encKey); decErr == nil && strings.TrimSpace(pt) != "" {
					extraEnv = append(extraEnv, envVar+"="+strings.TrimSpace(pt))
				}
			}
		}
	}

	if toolsDir != "" {
		toolsBinDir = filepath.Join(toolsDir, "node_modules", ".bin")
	}
	if miseDir != "" {
		extraBinDirs = append(extraBinDirs, filepath.Join(miseDir, "shims"))
		if strings.TrimSpace(os.Getenv("MISE_DATA_DIR")) == "" {
			extraEnv = append(extraEnv, "MISE_DATA_DIR="+miseDir)
		}
		if strings.TrimSpace(os.Getenv("MISE_CONFIG_DIR")) == "" {
			extraEnv = append(extraEnv, "MISE_CONFIG_DIR="+filepath.Join(miseDir, "config"))
		}
		if strings.TrimSpace(os.Getenv("MISE_STATE_DIR")) == "" {
			extraEnv = append(extraEnv, "MISE_STATE_DIR="+filepath.Join(miseDir, "state"))
		}
		if strings.TrimSpace(os.Getenv("MISE_CACHE_DIR")) == "" {
			extraEnv = append(extraEnv, "MISE_CACHE_DIR="+filepath.Join(filepath.Dir(miseDir), "cache", "mise"))
		}
		if strings.TrimSpace(os.Getenv("MISE_YES")) == "" {
			extraEnv = append(extraEnv, "MISE_YES=1")
		}
	}

	return mcpCfg, toolsBinDir, extraBinDirs, extraEnv
}

// Cancel terminates an active agent run cleanly via its OS process group.
func (m *Manager) Cancel(runID string) error {
	m.mu.Lock()
	h, ok := m.active[runID]
	m.mu.Unlock()
	if !ok {
		return ErrRunNotActive
	}
	return h.Cancel()
}

func (m *Manager) supervise(proj store.Project, iss store.Issue, ag store.Agent, runRec store.AgentRun, handle RunHandle, releaseSlot func()) {
	var releaseOnce sync.Once
	release := func() {
		releaseOnce.Do(func() {
			m.mu.Lock()
			delete(m.active, runRec.ID)
			m.mu.Unlock()
			releaseSlot()
		})
	}
	defer release()

	ctx := context.Background()
	seq := 0
	var lastCost float64
	var lastIn, lastOut, lastCache int64
	budgetTripped := false

	for ev := range handle.Events() {
		seq++
		stored, err := m.store.AppendRunEvent(ctx, runRec.ID, seq, ev.Kind, ev)
		if err == nil {
			m.bus.Publish(events.Event{
				Type:      "run.event",
				ProjectID: proj.ID,
				EntityID:  runRec.ID,
				Payload:   stored,
			})
		}

		// Live usage & real budget circuit breaker.
		if ev.Kind == "usage" {
			if ev.TokensIn > lastIn {
				lastIn = ev.TokensIn
			}
			if ev.TokensOut > lastOut {
				lastOut = ev.TokensOut
			}
			if ev.CacheReadTokens > lastCache {
				lastCache = ev.CacheReadTokens
			}
			if ev.CostUSD > lastCost {
				lastCost = ev.CostUSD
			}
			_ = m.store.TouchAgentRunHeartbeat(ctx, runRec.ID, ev.SessionID, lastIn, lastOut, lastCache, lastCost)

			if !budgetTripped && iss.BudgetUSD > 0 && (iss.CostUSD+lastCost) >= iss.BudgetUSD {
				budgetTripped = true
				_ = handle.Cancel()
				m.bus.Publish(events.Event{
					Type:      "budget.alert",
					ProjectID: proj.ID,
					EntityID:  iss.ID,
					Payload: map[string]any{
						"issue_key": iss.Key,
						"spent_usd": iss.CostUSD + lastCost,
						"limit_usd": iss.BudgetUSD,
					},
				})
			}
		} else {
			_ = m.store.TouchAgentRunHeartbeat(ctx, runRec.ID, ev.SessionID, lastIn, lastOut, lastCache, lastCost)
		}
	}

	res := handle.Wait()
	if res.CostUSD < lastCost {
		res.CostUSD = lastCost
	}
	if res.TokensIn < lastIn {
		res.TokensIn = lastIn
	}
	if res.TokensOut < lastOut {
		res.TokensOut = lastOut
	}
	if res.CacheReadTokens < lastCache {
		res.CacheReadTokens = lastCache
	}

	finalStatus := "succeeded"
	switch {
	case budgetTripped:
		finalStatus = "canceled"
		res.ErrorSummary = fmt.Sprintf("Budget circuit breaker tripped ($%.2f / $%.2f)", iss.CostUSD+res.CostUSD, iss.BudgetUSD)
	case res.TimedOut:
		finalStatus = "timed_out"
	case res.Canceled:
		finalStatus = "canceled"
	case res.ExitCode != 0:
		finalStatus = "failed"
	}

	_ = m.store.FinishAgentRun(ctx, runRec.ID, finalStatus, res.ExitCode, res.ErrorSummary, res.SessionID, res.TokensIn, res.TokensOut, res.CacheReadTokens, res.CostUSD)

	// Roll real tokens & USD spend up onto the issue.
	if latestIss, err := m.store.GetIssue(ctx, proj.ID, iss.ID); err == nil {
		latestIss.CostUSD += res.CostUSD
		latestIss.TokensIn += res.TokensIn
		latestIss.TokensOut += res.TokensOut
		if budgetTripped {
			latestIss.Status = domain.StatusEscalated
			latestIss.NeedsHuman = true
			latestIss.HumanReason = res.ErrorSummary
		} else if finalStatus == "failed" || finalStatus == "timed_out" {
			latestIss.NeedsHuman = true
			latestIss.HumanReason = fmt.Sprintf("Agent @%s run %s (exit %d): %s", ag.Handle, finalStatus, res.ExitCode, truncate(res.ErrorSummary, 160))
		}
		_, _ = m.store.UpdateIssue(ctx, latestIss, "")
		if latestIss.Status == domain.StatusDone {
			_ = m.store.SyncStoryOutcomeTelemetry(ctx, latestIss.ID, latestIss.TokensIn+latestIss.TokensOut, latestIss.CostUSD)
		}
		if budgetTripped {
			m.bus.Publish(events.Event{Type: "issue.updated", ProjectID: proj.ID, EntityID: latestIss.ID, Payload: latestIss})
		}
	}

	// Post agent's final summary (or clear failure diagnostic) as a comment on the ticket!
	commentBody := strings.TrimSpace(res.LastMessage)
	if commentBody == "" && (finalStatus == "failed" || finalStatus == "timed_out") && strings.TrimSpace(res.ErrorSummary) != "" {
		commentBody = fmt.Sprintf("**Run %s (exit %d):**\n```\n%s\n```", finalStatus, res.ExitCode, truncate(strings.TrimSpace(res.ErrorSummary), 1500))
	}
	if commentBody != "" {
		cmt, err := m.store.CreateComment(ctx, store.IssueComment{
			ID:            uuid.NewString(),
			ProjectID:     proj.ID,
			IssueID:       iss.ID,
			AuthorAgentID: ag.ID,
			Kind:          domain.CommentRegular,
			Body:          truncate(commentBody, 4000),
		})
		if err == nil {
			cmt.AuthorName = ag.Name
			cmt.AuthorKind = "agent"
			cmt.AuthorColor = ag.AvatarColor
			m.bus.Publish(events.Event{Type: "comment.created", ProjectID: proj.ID, EntityID: iss.ID, Payload: cmt})
		}
	}

	// Restore agent status.
	ag.Status = "idle"
	if budgetTripped || finalStatus == "failed" {
		ag.Status = "blocked"
	}
	_, _ = m.store.UpdateAgent(ctx, ag)

	// Release active issue/project slot BEFORE publishing run.finished so
	// Orchestrator reacting to run.finished never sees a stale HasActiveIssueRun!
	release()

	m.bus.Publish(events.Event{
		Type:      "run.finished",
		ProjectID: proj.ID,
		EntityID:  runRec.ID,
		Payload: map[string]any{
			"run_id":    runRec.ID,
			"issue_id":  iss.ID,
			"kind":      runRec.Kind,
			"status":    finalStatus,
			"exit_code": res.ExitCode,
			"cost_usd":  res.CostUSD,
		},
	})
}

func buildIssuePrompt(proj store.Project, iss store.Issue, ag store.Agent, kind string, memories []store.Memory) string {
	var b strings.Builder
	if ag.SystemPrompt != "" {
		b.WriteString(ag.SystemPrompt + "\n\n")
	}
	fmt.Fprintf(&b, "Project: %s (%s)\n", proj.Name, proj.Key)
	fmt.Fprintf(&b, "Issue: %s — %s\n", iss.Key, iss.Title)
	fmt.Fprintf(&b, "Type: %s | Priority: %s | Discipline: %s | Branch: %s\n", iss.IssueType, iss.Priority, iss.Discipline, iss.BranchName)
	fmt.Fprintf(&b, "Task Mode: %s\n\n", kind)
	if iss.Description != "" {
		b.WriteString("Description:\n" + iss.Description + "\n\n")
	}
	if len(iss.AcceptanceCriteria) > 0 {
		b.WriteString("Acceptance Criteria:\n")
		for _, ac := range iss.AcceptanceCriteria {
			mark := "[ ]"
			if ac.Done {
				mark = "[x]"
			}
			fmt.Fprintf(&b, "- %s %s\n", mark, ac.Text)
		}
		b.WriteString("\n")
	}
	if len(memories) > 0 {
		b.WriteString("Repository & Global Engineering Lessons (apply these):\n")
		for _, m := range memories {
			fmt.Fprintf(&b, "- [%s/%s] %s\n", m.Scope, m.Category, m.Lesson)
		}
		b.WriteString("\n")
	}
	b.WriteString("Execution instructions:\n")
	b.WriteString("1. You are operating inside CADENCE (NOT Shepherd or Jira). Use ONLY Cadence MCP tools.\n")
	b.WriteString("2. You are already inside the isolated Git worktree checked out on branch " + iss.BranchName + ".\n")
	if ag.Role == domain.RoleReviewer || iss.Discipline == domain.DisciplineQA || iss.Discipline == domain.DisciplineSecurity {
		b.WriteString("3. Execute the required QA/security verification thoroughly and commit your report/tests (`git add -A && git commit -m \"...\"`) on this branch.\n")
		b.WriteString("4. If ALL verification checks pass: call `cadence_submit_for_review` with issue_key=" + iss.Key + " and agent_handle=" + ag.Handle + " so the Lead Architect or peer reviewer can sign off.\n")
		epicArg := ""
		if iss.EpicID != "" {
			epicArg = ", epic_id=" + iss.EpicID
		}
		b.WriteString("5. If you discover defects in already-merged stories:\n")
		b.WriteString("   a) File a concrete Bug ticket via `cadence_create_issue` (`issue_type=\"bug\"`, `status=\"todo\"`, `priority=\"high\"`" + epicArg + ", explicit `discipline`, file/line reproduction details, and verifiable `acceptance_criteria`).\n")
		b.WriteString("   b) Link it as a blocker via `cadence_add_dependency` with `issue_key=\"" + iss.Key + "\"` and `depends_on_key=\"<new_bug_key>\"` so this verification story automatically unblocks after the fix merges.\n")
		b.WriteString("   c) Call `cadence_report_blocked` with `issue_key=\"" + iss.Key + "\"`, `agent_handle=\"" + ag.Handle + "\"`, and a concise summary citing the newly filed Bug key(s).\n")
	} else {
		b.WriteString("3. Implement all requirements and acceptance criteria cleanly, and write/run automated tests to verify.\n")
		b.WriteString("4. Stage and commit all changes (`git add -A && git commit -m \"...\"`) on this branch.\n")
		b.WriteString("5. If Cadence MCP tools are available, call `cadence_submit_for_review` with issue_key=" + iss.Key + " and agent_handle=" + ag.Handle + ". ")
		b.WriteString("If MCP tools are not loaded in your CLI, submit via: `curl -sf -X POST \"$CADENCE_MCP_URL\" -H \"Authorization: Bearer $CADENCE_MCP_TOKEN\" -H \"Content-Type: application/json\" -d '{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/call\",\"params\":{\"name\":\"cadence_submit_for_review\",\"arguments\":{\"issue_key\":\"" + iss.Key + "\",\"agent_handle\":\"" + ag.Handle + "\",\"summary\":\"<concise summary>\"}}}'`.\n")
	}
	return b.String()
}

func extractCadenceMCPFromConfig(raw []byte) (endpoint, token string) {
	var doc struct {
		MCPServers map[string]struct {
			Args []string `json:"args"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return "", ""
	}
	srv, ok := doc.MCPServers["cadence"]
	if !ok {
		return "", ""
	}
	for i := 0; i < len(srv.Args)-1; i++ {
		switch srv.Args[i] {
		case "--url":
			endpoint = srv.Args[i+1]
		case "--token":
			token = srv.Args[i+1]
		}
	}
	return endpoint, token
}

// ensureGeminiMCPSettings merges Cadence's project MCP server entry into
// <workDir>/.gemini/settings.json (mode 0600, atomic rename) and excludes it
// via .git/info/exclude so Gemini CLI gets all 13 Cadence MCP tools without
// dirtying git status or clobbering existing project Gemini settings.
func ensureGeminiMCPSettings(ctx context.Context, repoRoot, workDir, mcpURL, mcpToken string) error {
	if repoRoot != "" {
		_ = vcs.EnsureLocalExclude(ctx, repoRoot, ".gemini/settings.json")
	}
	geminiDir := filepath.Join(workDir, ".gemini")
	if err := os.MkdirAll(geminiDir, 0o700); err != nil {
		return err
	}
	settingsPath := filepath.Join(geminiDir, "settings.json")

	doc := make(map[string]any)
	if raw, err := os.ReadFile(settingsPath); err == nil && len(strings.TrimSpace(string(raw))) > 0 {
		_ = json.Unmarshal(raw, &doc)
	}
	servers, ok := doc["mcpServers"].(map[string]any)
	if !ok || servers == nil {
		servers = make(map[string]any)
	}
	servers["cadence"] = map[string]any{
		"url":  mcpURL,
		"type": "http",
		"headers": map[string]string{
			"Authorization": "Bearer " + mcpToken,
		},
		"trust": true,
	}
	doc["mcpServers"] = servers

	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(geminiDir, ".settings.json.*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, settingsPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}
