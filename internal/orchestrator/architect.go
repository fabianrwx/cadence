package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fabianrwx/cadence/internal/domain"
	"github.com/fabianrwx/cadence/internal/events"
	"github.com/fabianrwx/cadence/internal/runner"
	"github.com/fabianrwx/cadence/internal/store"
)

type activeArchTurn struct {
	handle    runner.RunHandle
	agentName string
	provider  string
	model     string
	startedAt string
	tokensIn  int64
	tokensOut int64
	cacheRead int64
	costUSD   float64
	events    []LiveStreamItem
}

// ArchitectState is the snapshot returned by GET /api/projects/{key}/architect.
type ArchitectState struct {
	AgentName      string                   `json:"agent_name"`
	AgentHandle    string                   `json:"agent_handle"`
	Provider       string                   `json:"provider"`
	Model          string                   `json:"model"`
	Active         bool                     `json:"active"`
	ActiveStarted  string                   `json:"active_started_at,omitempty"`
	ActiveEvents   []LiveStreamItem         `json:"active_events"`
	SessionID      string                   `json:"session_id,omitempty"`
	Messages       []store.ArchitectMessage `json:"messages"`
	TotalTokensIn  int64                    `json:"total_tokens_in"`
	TotalTokensOut int64                    `json:"total_tokens_out"`
	TotalCostUSD   float64                  `json:"total_cost_usd"`
}

func (o *Orchestrator) selectLeadAgent(ctx context.Context, projectID string) (*store.Agent, error) {
	agents, err := o.store.ListAgents(ctx, projectID)
	if err != nil {
		return nil, err
	}
	for i := range agents {
		if agents[i].Enabled && agents[i].Role == domain.RoleLead {
			return &agents[i], nil
		}
	}
	for i := range agents {
		if agents[i].Enabled {
			return &agents[i], nil
		}
	}
	return nil, errors.New("no enabled Lead Architect or agent configured for this project")
}

// GetArchitectState returns the project's persistent Lead Architect planning
// chat history plus any live streaming events from an in-flight turn.
func (o *Orchestrator) GetArchitectState(ctx context.Context, projKeyOrID string) (ArchitectState, error) {
	proj, err := o.store.GetProjectByKeyOrID(ctx, projKeyOrID)
	if err != nil {
		return ArchitectState{}, err
	}
	msgs, err := o.store.ListArchitectMessages(ctx, proj.ID, 200)
	if err != nil {
		return ArchitectState{}, err
	}

	st := ArchitectState{
		ActiveEvents: make([]LiveStreamItem, 0),
		Messages:     msgs,
	}
	if lead, lErr := o.selectLeadAgent(ctx, proj.ID); lErr == nil && lead != nil {
		st.AgentName = lead.Name
		st.AgentHandle = lead.Handle
		st.Provider = lead.Provider
		st.Model = lead.Model
	}

	for _, m := range msgs {
		st.TotalTokensIn += m.TokensIn
		st.TotalTokensOut += m.TokensOut
		st.TotalCostUSD += m.CostUSD
		if m.Role == "assistant" && m.CLISessionID != "" && (st.Provider == "" || strings.EqualFold(m.Provider, st.Provider)) {
			st.SessionID = m.CLISessionID
		}
	}

	o.mu.Lock()
	if cur := o.archTurns[proj.ID]; cur != nil {
		st.Active = true
		st.ActiveStarted = cur.startedAt
		st.ActiveEvents = append([]LiveStreamItem(nil), cur.events...)
		st.TotalTokensIn += cur.tokensIn
		st.TotalTokensOut += cur.tokensOut
		st.TotalCostUSD += cur.costUSD
	}
	o.mu.Unlock()

	return st, nil
}

// SendArchitectMessage persists a user message into the project's Lead
// Architect chat and dispatches the Lead Architect asynchronously against the
// repository with full MCP tool access and provider-matched --resume support.
func (o *Orchestrator) SendArchitectMessage(ctx context.Context, projKeyOrID, authorName, content string) (store.ArchitectMessage, error) {
	content = strings.TrimSpace(content)
	if content == "" {
		return store.ArchitectMessage{}, errors.New("message content is required")
	}
	proj, err := o.store.GetProjectByKeyOrID(ctx, projKeyOrID)
	if err != nil {
		return store.ArchitectMessage{}, err
	}
	lead, err := o.selectLeadAgent(ctx, proj.ID)
	if err != nil {
		return store.ArchitectMessage{}, err
	}

	o.mu.Lock()
	if o.archTurns[proj.ID] != nil {
		o.mu.Unlock()
		return store.ArchitectMessage{}, store.ErrConflict
	}
	// Reserve the project turn slot immediately to prevent concurrent double-sends.
	turn := &activeArchTurn{
		agentName: lead.Name,
		provider:  lead.Provider,
		model:     lead.Model,
		startedAt: time.Now().UTC().Format(time.RFC3339),
		events:    make([]LiveStreamItem, 0, 32),
	}
	o.archTurns[proj.ID] = turn
	o.mu.Unlock()

	releaseTurn := func() {
		o.mu.Lock()
		delete(o.archTurns, proj.ID)
		o.mu.Unlock()
	}

	// Check prior messages for a provider-matching CLI session ID to --resume.
	priorMsgs, _ := o.store.ListArchitectMessages(ctx, proj.ID, 50)
	var resumeID string
	for i := len(priorMsgs) - 1; i >= 0; i-- {
		m := priorMsgs[i]
		if m.Role == "assistant" && m.CLISessionID != "" && strings.EqualFold(m.Provider, lead.Provider) {
			resumeID = m.CLISessionID
			break
		}
	}

	if authorName == "" {
		authorName = "You"
	}
	userMsg, err := o.store.CreateArchitectMessage(ctx, store.ArchitectMessage{
		ProjectID:  proj.ID,
		Role:       "user",
		AuthorName: authorName,
		Content:    content,
		Status:     "done",
	})
	if err != nil {
		releaseTurn()
		return store.ArchitectMessage{}, err
	}

	o.mu.Lock()
	ensureMCP := o.ensureMCP
	o.mu.Unlock()
	if ensureMCP != nil {
		if mErr := ensureMCP(ctx, proj.Key); mErr != nil {
			log.Printf("architect: ensure MCP config for %s warning: %v", proj.Key, mErr)
		}
	}

	prompt := o.buildArchitectPrompt(ctx, proj, *lead, priorMsgs, content, resumeID != "")

	var mcpCfg, toolsBinDir string
	var extraBinDirs, extraEnv []string
	if o.runs != nil {
		mcpCfg, toolsBinDir, extraBinDirs, extraEnv = o.runs.PrepareRunEnv(ctx, proj, *lead, proj.RootDir, o.baseAPIURL)
	} else if proj.RootDir != "" {
		if _, statErr := os.Stat(filepath.Join(proj.RootDir, ".mcp.json")); statErr == nil {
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
		Prompt:        prompt,
		ResumeID:      resumeID,
		MCPConfigPath: mcpCfg,
		ToolsBinDir:   toolsBinDir,
		ExtraBinDirs:  extraBinDirs,
		ExtraEnv:      extraEnv,
		Timeout:       10 * time.Minute,
	})
	if err != nil {
		releaseTurn()
		_, _ = o.store.CreateArchitectMessage(ctx, store.ArchitectMessage{
			ProjectID:  proj.ID,
			Role:       "assistant",
			AuthorName: lead.Name,
			Provider:   lead.Provider,
			Model:      lead.Model,
			Content:    "Failed to launch Lead Architect CLI: " + err.Error(),
			Status:     "failed",
		})
		return userMsg, err
	}

	o.mu.Lock()
	turn.handle = handle
	o.mu.Unlock()

	o.bus.Publish(events.Event{
		Type:      "architect.started",
		ProjectID: proj.ID,
		EntityID:  userMsg.ID,
		Payload:   map[string]any{"agent": lead.Name, "provider": lead.Provider, "model": lead.Model},
	})

	go o.superviseArchitectTurn(proj, *lead, turn, handle, resumeID)
	return userMsg, nil
}

func (o *Orchestrator) buildArchitectPrompt(ctx context.Context, proj store.Project, lead store.Agent, prior []store.ArchitectMessage, userMessage string, resuming bool) string {
	if resuming {
		return userMessage
	}
	var b strings.Builder
	if lead.SystemPrompt != "" {
		b.WriteString(lead.SystemPrompt + "\n\n")
	}
	fmt.Fprintf(&b, "You are the Lead Architect (%s) for project %s (%s) in an interactive planning conversation with the engineering team.\n", lead.Name, proj.Name, proj.Key)
	if proj.Description != "" {
		fmt.Fprintf(&b, "Project Description: %s\n", proj.Description)
	}
	if proj.RootDir != "" {
		fmt.Fprintf(&b, "Repository Directory: %s (you have full read access to inspect code, docs, and requirements files).\n", proj.RootDir)
	}
	b.WriteString("\nIMPORTANT — Board & MCP Tool Rules:\n")
	b.WriteString("- You are operating inside CADENCE (NOT Shepherd, Jira, or Linear). Ignore any legacy repository docs or CLAUDE.md/AGENTS.md notes referencing Shepherd or other issue trackers.\n")
	b.WriteString("- Use ONLY Cadence MCP tools (`cadence_list_board`, `cadence_get_issue`, `cadence_create_epic`, `cadence_create_issue`, `cadence_add_dependency`, `cadence_refine_issue`, `cadence_list_memories`).\n")
	b.WriteString("- Always verify the real Cadence key returned by each tool call (e.g. `PROJ-1`, `PROJ-E1`) before reporting created items.\n")
	b.WriteString("- If you are only brainstorming or asked for a plan/review, respond clearly in Markdown WITHOUT modifying source files or creating tickets until asked.\n")
	b.WriteString("- If MCP tools are unavailable in your CLI, invoke them via `curl -sf -X POST \"$CADENCE_MCP_URL\" -H \"Authorization: Bearer $CADENCE_MCP_TOKEN\" -H \"Content-Type: application/json\" -d '{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/call\",\"params\":{\"name\":\"cadence_create_issue\",\"arguments\":{...}}}'`.\n\n")

	if epics, err := o.store.ListEpics(ctx, proj.ID, proj.Key); err == nil && len(epics) > 0 {
		b.WriteString("Current Epics:\n")
		for _, ep := range epics {
			fmt.Fprintf(&b, "- %s (%s): %s [%d/%d done]\n", ep.Key, ep.ID, ep.Title, ep.DoneIssues, ep.TotalIssues)
		}
		b.WriteString("\n")
	}
	if memories, err := o.store.ListEffectiveMemories(ctx, proj.ID, 6); err == nil && len(memories) > 0 {
		b.WriteString("Repository Engineering Lessons:\n")
		for _, m := range memories {
			fmt.Fprintf(&b, "- [%s] %s\n", m.Category, m.Lesson)
		}
		b.WriteString("\n")
	}

	// If we have prior thread history (e.g., after provider switch where --resume isn't possible), include recent turns for continuity.
	if len(prior) > 0 {
		start := 0
		if len(prior) > 8 {
			start = len(prior) - 8
		}
		b.WriteString("Recent Conversation Context:\n")
		for _, m := range prior[start:] {
			txt := m.Content
			if len(txt) > 600 {
				txt = txt[:600] + "..."
			}
			fmt.Fprintf(&b, "%s (%s): %s\n", strings.ToUpper(m.Role), m.AuthorName, txt)
		}
		b.WriteString("\n")
	}

	b.WriteString("User Request:\n")
	b.WriteString(userMessage)
	return b.String()
}

func (o *Orchestrator) superviseArchitectTurn(proj store.Project, lead store.Agent, turn *activeArchTurn, handle runner.RunHandle, prevSessionID string) {
	defer func() {
		o.mu.Lock()
		if o.archTurns[proj.ID] == turn {
			delete(o.archTurns, proj.ID)
		}
		o.mu.Unlock()
	}()

	var (
		seq          int
		sessionID    = prevSessionID
		msgChunks    []string
		toolCalls    []store.ArchitectToolCall
		lastErr      string
	)

	for ev := range handle.Events() {
		if ev.SessionID != "" {
			sessionID = ev.SessionID
		}
		if ev.Kind == "error" && strings.TrimSpace(ev.Text) != "" {
			lastErr = strings.TrimSpace(ev.Text)
		}
		if ev.Kind == "message" && ev.Text != "" {
			if ev.Delta {
				if len(msgChunks) > 0 {
					msgChunks[len(msgChunks)-1] += ev.Text
				} else {
					msgChunks = append(msgChunks, ev.Text)
				}
			} else if trimmed := strings.TrimSpace(ev.Text); trimmed != "" {
				// Claude Code emits the final assistant text in both the `assistant`
				// turn and the terminal `result` event; deduplicate identical chunks.
				if len(msgChunks) == 0 || strings.TrimSpace(msgChunks[len(msgChunks)-1]) != trimmed {
					msgChunks = append(msgChunks, trimmed)
				}
			}
		}
		if ev.Kind == "tool_call" && ev.ToolName != "" && len(toolCalls) < 40 {
			toolCalls = append(toolCalls, store.ArchitectToolCall{
				Name:  ev.ToolName,
				Input: ev.ToolInput,
			})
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
		if ev.TokensIn > 0 {
			turn.tokensIn += ev.TokensIn
		}
		if ev.TokensOut > 0 {
			turn.tokensOut += ev.TokensOut
		}
		if ev.CacheReadTokens > 0 {
			turn.cacheRead += ev.CacheReadTokens
		}
		if ev.CostUSD > 0 {
			turn.costUSD = ev.CostUSD
		}
		if ev.Kind != "usage" {
			turn.events = append(turn.events, item)
			if len(turn.events) > 120 {
				turn.events = turn.events[len(turn.events)-120:]
			}
		}
		o.mu.Unlock()

		o.bus.Publish(events.Event{
			Type:      "architect.event",
			ProjectID: proj.ID,
			EntityID:  proj.ID,
			Payload:   item,
		})
	}

	res := handle.Wait()
	if res.SessionID != "" {
		sessionID = res.SessionID
	}

	o.mu.Lock()
	tokensIn := turn.tokensIn
	tokensOut := turn.tokensOut
	cacheRead := turn.cacheRead
	costUSD := turn.costUSD
	o.mu.Unlock()
	if res.TokensIn > tokensIn {
		tokensIn = res.TokensIn
	}
	if res.TokensOut > tokensOut {
		tokensOut = res.TokensOut
	}
	if res.CacheReadTokens > cacheRead {
		cacheRead = res.CacheReadTokens
	}
	if res.CostUSD > costUSD {
		costUSD = res.CostUSD
	}

	status := "done"
	content := strings.TrimSpace(res.LastMessage)
	if len(msgChunks) > 0 {
		joined := strings.TrimSpace(strings.Join(msgChunks, "\n\n"))
		if len(joined) > len(content) {
			content = joined
		}
	}
	if res.Canceled {
		status = "canceled"
		if content == "" {
			content = "_Turn canceled by user._"
		}
	} else if res.TimedOut || res.ExitCode != 0 {
		status = "failed"
		errTxt := strings.TrimSpace(res.ErrorSummary)
		if errTxt == "" {
			errTxt = lastErr
		}
		if errTxt == "" {
			errTxt = fmt.Sprintf("CLI exited with code %d", res.ExitCode)
		}
		if content == "" {
			content = "**Error:** " + errTxt
		} else {
			content += "\n\n**Error:** " + errTxt
		}
	}
	if content == "" {
		content = "_Completed with no text output._"
	}

	saved, err := o.store.CreateArchitectMessage(context.Background(), store.ArchitectMessage{
		ProjectID:       proj.ID,
		Role:            "assistant",
		AuthorName:      lead.Name,
		Content:         content,
		Provider:        lead.Provider,
		Model:           lead.Model,
		CLISessionID:    sessionID,
		TokensIn:        tokensIn,
		TokensOut:       tokensOut,
		CacheReadTokens: cacheRead,
		CostUSD:         costUSD,
		ToolCalls:       toolCalls,
		Status:          status,
	})
	if err != nil {
		log.Printf("architect: persist assistant reply error: %v", err)
	}

	o.bus.Publish(events.Event{
		Type:      "architect.finished",
		ProjectID: proj.ID,
		EntityID:  saved.ID,
		Payload:   map[string]any{"status": status, "message_id": saved.ID},
	})
}

// CancelArchitectTurn stops an in-flight Lead Architect planning chat turn.
func (o *Orchestrator) CancelArchitectTurn(ctx context.Context, projKeyOrID string) error {
	proj, err := o.store.GetProjectByKeyOrID(ctx, projKeyOrID)
	if err != nil {
		return err
	}
	o.mu.Lock()
	turn := o.archTurns[proj.ID]
	var h runner.RunHandle
	if turn != nil {
		h = turn.handle
	}
	o.mu.Unlock()
	if h == nil {
		return errors.New("no active Lead Architect turn to cancel")
	}
	return h.Cancel()
}

// ClearArchitectThread cancels any active turn and clears the project's Lead
// Architect chat history so the next message starts a fresh session.
func (o *Orchestrator) ClearArchitectThread(ctx context.Context, projKeyOrID string) error {
	proj, err := o.store.GetProjectByKeyOrID(ctx, projKeyOrID)
	if err != nil {
		return err
	}
	_ = o.CancelArchitectTurn(ctx, proj.ID)
	if err := o.store.ClearArchitectMessages(ctx, proj.ID); err != nil {
		return err
	}
	o.bus.Publish(events.Event{
		Type:      "architect.cleared",
		ProjectID: proj.ID,
		EntityID:  proj.ID,
	})
	return nil
}
