package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/fabianrwx/cadence/internal/domain"
)

func (s *Store) CreateAgent(ctx context.Context, a Agent) (Agent, error) {
	now := nowUTC()
	if a.Provider == "" {
		a.Provider = "claude"
	}
	if a.CLICommand == "" {
		a.CLICommand = a.Provider
	}
	if a.Role == "" {
		a.Role = domain.RoleDeveloper
	}
	if a.Discipline == "" {
		a.Discipline = domain.DisciplineGeneral
	}
	if a.EffortTier == "" {
		a.EffortTier = "medium"
	}
	if a.AvatarColor == "" {
		a.AvatarColor = "#0052CC"
	}
	if a.Status == "" {
		a.Status = "idle"
	}
	a.CreatedAt = now
	a.UpdatedAt = now

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO agents (
			id, project_id, name, handle, provider, model, cli_command,
			role, discipline, effort_tier, avatar_color, system_prompt,
			status, enabled, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.ProjectID, a.Name, a.Handle, a.Provider, a.Model, a.CLICommand,
		string(a.Role), string(a.Discipline), a.EffortTier, a.AvatarColor, a.SystemPrompt,
		a.Status, boolToInt(a.Enabled), a.CreatedAt, a.UpdatedAt,
	)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return Agent{}, fmt.Errorf("%w: agent handle @%s already exists in project", ErrConflict, a.Handle)
		}
		return Agent{}, err
	}
	return a, nil
}

func (s *Store) ListAgents(ctx context.Context, projectID string) ([]Agent, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, project_id, name, handle, provider, model, cli_command,
		       role, discipline, effort_tier, avatar_color, system_prompt,
		       status, enabled, created_at, updated_at
		FROM agents WHERE project_id = ? ORDER BY created_at ASC`, projectID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Agent, 0)
	for rows.Next() {
		var a Agent
		var role, disc string
		var enabled int
		if err := rows.Scan(
			&a.ID, &a.ProjectID, &a.Name, &a.Handle, &a.Provider, &a.Model, &a.CLICommand,
			&role, &disc, &a.EffortTier, &a.AvatarColor, &a.SystemPrompt,
			&a.Status, &enabled, &a.CreatedAt, &a.UpdatedAt,
		); err != nil {
			return nil, err
		}
		a.Role = domain.AgentRole(role)
		a.Discipline = domain.Discipline(disc)
		a.Enabled = enabled != 0
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) UpdateAgent(ctx context.Context, a Agent) (Agent, error) {
	a.UpdatedAt = nowUTC()
	res, err := s.db.ExecContext(ctx, `
		UPDATE agents SET
			name = ?, handle = ?, provider = ?, model = ?, cli_command = ?,
			role = ?, discipline = ?, effort_tier = ?, avatar_color = ?,
			system_prompt = ?, status = ?, enabled = ?, updated_at = ?
		WHERE id = ? AND project_id = ?`,
		a.Name, a.Handle, a.Provider, a.Model, a.CLICommand,
		string(a.Role), string(a.Discipline), a.EffortTier, a.AvatarColor,
		a.SystemPrompt, a.Status, boolToInt(a.Enabled), a.UpdatedAt,
		a.ID, a.ProjectID,
	)
	if err != nil {
		return Agent{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Agent{}, ErrNotFound
	}
	return a, nil
}

func (s *Store) DeleteAgent(ctx context.Context, projectID, agentID string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM agents WHERE id = ? AND project_id = ?`, agentID, projectID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Agent Runs & Run Events ---

func (s *Store) CreateAgentRun(ctx context.Context, r AgentRun) (AgentRun, error) {
	now := nowUTC()
	if r.StartedAt == "" {
		r.StartedAt = now
	}
	if r.HeartbeatAt == "" {
		r.HeartbeatAt = now
	}
	if r.Status == "" {
		r.Status = "queued"
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO agent_runs (
			id, project_id, issue_id, agent_id, kind, status, provider, model,
			cli_session_id, worktree_path, prompt_summary, exit_code, error_summary,
			tokens_in, tokens_out, cache_read_tokens, cost_usd, started_at, heartbeat_at, finished_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.ProjectID, r.IssueID, nullStr(r.AgentID), r.Kind, r.Status, r.Provider, r.Model,
		r.CLISessionID, r.WorktreePath, r.PromptSummary, r.ExitCode, r.ErrorSummary,
		r.TokensIn, r.TokensOut, r.CacheReadTokens, r.CostUSD, r.StartedAt, r.HeartbeatAt, r.FinishedAt,
	)
	if err != nil {
		return AgentRun{}, err
	}
	return r, nil
}

func (s *Store) ListRunsByIssue(ctx context.Context, issueID string) ([]AgentRun, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT r.id, r.project_id, r.issue_id, COALESCE(r.agent_id, ''), COALESCE(a.name, ''),
		       r.kind, r.status, r.provider, r.model, r.cli_session_id, r.worktree_path,
		       r.prompt_summary, r.exit_code, r.error_summary,
		       r.tokens_in, r.tokens_out, r.cache_read_tokens, r.cost_usd,
		       r.started_at, r.heartbeat_at, r.finished_at
		FROM agent_runs r
		LEFT JOIN agents a ON a.id = r.agent_id
		WHERE r.issue_id = ?
		ORDER BY r.started_at DESC`, issueID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AgentRun, 0)
	for rows.Next() {
		var r AgentRun
		if err := rows.Scan(
			&r.ID, &r.ProjectID, &r.IssueID, &r.AgentID, &r.AgentName,
			&r.Kind, &r.Status, &r.Provider, &r.Model, &r.CLISessionID, &r.WorktreePath,
			&r.PromptSummary, &r.ExitCode, &r.ErrorSummary,
			&r.TokensIn, &r.TokensOut, &r.CacheReadTokens, &r.CostUSD,
			&r.StartedAt, &r.HeartbeatAt, &r.FinishedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) AppendRunEvent(ctx context.Context, runID string, seq int, kind string, payload any) (RunEvent, error) {
	b, err := json.Marshal(payload)
	if err != nil {
		return RunEvent{}, err
	}
	now := nowUTC()
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO run_events (run_id, seq, kind, payload_json, created_at)
		VALUES (?, ?, ?, ?, ?)`, runID, seq, kind, string(b), now,
	)
	if err != nil {
		return RunEvent{}, err
	}
	id, _ := res.LastInsertId()
	return RunEvent{ID: id, RunID: runID, Seq: seq, Kind: kind, PayloadJSON: b, CreatedAt: now}, nil
}

func (s *Store) ListRunEvents(ctx context.Context, runID string) ([]RunEvent, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, run_id, seq, kind, payload_json, created_at
		FROM run_events WHERE run_id = ? ORDER BY seq ASC, id ASC`, runID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]RunEvent, 0)
	for rows.Next() {
		var ev RunEvent
		var raw string
		if err := rows.Scan(&ev.ID, &ev.RunID, &ev.Seq, &ev.Kind, &raw, &ev.CreatedAt); err != nil {
			return nil, err
		}
		ev.PayloadJSON = json.RawMessage(raw)
		out = append(out, ev)
	}
	return out, rows.Err()
}

func (s *Store) TouchAgentRunHeartbeat(ctx context.Context, runID, sessionID string, tokensIn, tokensOut, cacheRead int64, costUSD float64) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE agent_runs SET
			heartbeat_at = ?,
			cli_session_id = CASE WHEN ? != '' THEN ? ELSE cli_session_id END,
			tokens_in = ?, tokens_out = ?, cache_read_tokens = ?, cost_usd = ?
		WHERE id = ?`,
		nowUTC(), sessionID, sessionID, tokensIn, tokensOut, cacheRead, costUSD, runID,
	)
	return err
}

func (s *Store) StartQueuedAgentRun(ctx context.Context, runID, workDir, sessionID string) error {
	now := nowUTC()
	res, err := s.db.ExecContext(ctx, `
		UPDATE agent_runs SET
			status = 'running', worktree_path = ?,
			cli_session_id = CASE WHEN ? != '' THEN ? ELSE cli_session_id END,
			started_at = ?, heartbeat_at = ?
		WHERE id = ? AND status = 'queued'`,
		workDir, sessionID, sessionID, now, now, runID,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) FinishAgentRun(ctx context.Context, runID, status string, exitCode int, errSummary, sessionID string, tokensIn, tokensOut, cacheRead int64, costUSD float64) error {
	now := nowUTC()
	_, err := s.db.ExecContext(ctx, `
		UPDATE agent_runs SET
			status = ?, exit_code = ?, error_summary = ?,
			cli_session_id = CASE WHEN ? != '' THEN ? ELSE cli_session_id END,
			tokens_in = ?, tokens_out = ?, cache_read_tokens = ?, cost_usd = ?,
			heartbeat_at = ?, finished_at = ?
		WHERE id = ?`,
		status, exitCode, errSummary, sessionID, sessionID,
		tokensIn, tokensOut, cacheRead, costUSD, now, now, runID,
	)
	return err
}

func (s *Store) SumProjectSpendUSD(ctx context.Context, projectID string) (float64, error) {
	var total float64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(cost_usd), 0) FROM issues WHERE project_id = ?`, projectID).Scan(&total)
	return total, err
}

// RecoverInterruptedRuns marks any agent_runs left in 'running' across a crash
// as failed and resets 'working' agents back to 'idle'.
func (s *Store) RecoverInterruptedRuns(ctx context.Context) (int64, error) {
	now := nowUTC()
	res, err := s.db.ExecContext(ctx, `
		UPDATE agent_runs SET status = 'failed', error_summary = 'interrupted by server restart', finished_at = ?
		WHERE status = 'running'`, now,
	)
	if err != nil {
		return 0, err
	}
	_, _ = s.db.ExecContext(ctx, `UPDATE agents SET status = 'idle', updated_at = ? WHERE status = 'working'`, now)
	n, _ := res.RowsAffected()
	return n, nil
}

// ListRunningAgentRuns returns all currently running runs across projects (for watchdog & UI status).
func (s *Store) ListRunningAgentRuns(ctx context.Context, projectID string) ([]AgentRun, error) {
	var rows *sql.Rows
	var err error
	if projectID == "" {
		rows, err = s.db.QueryContext(ctx, `
			SELECT r.id, r.project_id, r.issue_id, COALESCE(r.agent_id, ''), COALESCE(a.name, ''),
			       r.kind, r.status, r.provider, r.model, r.cli_session_id, r.worktree_path,
			       r.prompt_summary, r.exit_code, r.error_summary,
			       r.tokens_in, r.tokens_out, r.cache_read_tokens, r.cost_usd,
			       r.started_at, r.heartbeat_at, r.finished_at
			FROM agent_runs r
			LEFT JOIN agents a ON a.id = r.agent_id
			WHERE r.status = 'running' ORDER BY r.started_at ASC`)
	} else {
		rows, err = s.db.QueryContext(ctx, `
			SELECT r.id, r.project_id, r.issue_id, COALESCE(r.agent_id, ''), COALESCE(a.name, ''),
			       r.kind, r.status, r.provider, r.model, r.cli_session_id, r.worktree_path,
			       r.prompt_summary, r.exit_code, r.error_summary,
			       r.tokens_in, r.tokens_out, r.cache_read_tokens, r.cost_usd,
			       r.started_at, r.heartbeat_at, r.finished_at
			FROM agent_runs r
			LEFT JOIN agents a ON a.id = r.agent_id
			WHERE r.project_id = ? AND r.status = 'running' ORDER BY r.started_at ASC`, projectID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AgentRun, 0)
	for rows.Next() {
		var r AgentRun
		if err := rows.Scan(
			&r.ID, &r.ProjectID, &r.IssueID, &r.AgentID, &r.AgentName,
			&r.Kind, &r.Status, &r.Provider, &r.Model, &r.CLISessionID, &r.WorktreePath,
			&r.PromptSummary, &r.ExitCode, &r.ErrorSummary,
			&r.TokensIn, &r.TokensOut, &r.CacheReadTokens, &r.CostUSD,
			&r.StartedAt, &r.HeartbeatAt, &r.FinishedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListProjectMissionRuns returns enriched agent runs for a project ordered with
// live (running/queued) runs first, followed by recent finished runs.
func (s *Store) ListProjectMissionRuns(ctx context.Context, projectID string, limit int) ([]MissionRun, error) {
	if limit <= 0 || limit > 100 {
		limit = 40
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT r.id, r.project_id, r.issue_id, COALESCE(r.agent_id, ''), COALESCE(a.name, ''),
		       r.kind, r.status, r.provider, r.model, r.cli_session_id, r.worktree_path,
		       r.prompt_summary, r.exit_code, r.error_summary,
		       r.tokens_in, r.tokens_out, r.cache_read_tokens, r.cost_usd,
		       r.started_at, r.heartbeat_at, r.finished_at,
		       CASE WHEN i.id IS NOT NULL THEN p.key || '-' || i.number ELSE '' END,
		       COALESCE(i.title, ''), COALESCE(i.status, ''),
		       COALESCE(a.handle, ''), COALESCE(a.avatar_color, '#0052CC'), COALESCE(a.role, '')
		FROM agent_runs r
		JOIN projects p ON p.id = r.project_id
		LEFT JOIN issues i ON i.id = r.issue_id
		LEFT JOIN agents a ON a.id = r.agent_id
		WHERE r.project_id = ?
		ORDER BY CASE r.status WHEN 'running' THEN 0 WHEN 'queued' THEN 1 ELSE 2 END ASC,
		         r.started_at DESC
		LIMIT ?`, projectID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]MissionRun, 0)
	for rows.Next() {
		var mr MissionRun
		if err := rows.Scan(
			&mr.ID, &mr.ProjectID, &mr.IssueID, &mr.AgentID, &mr.AgentName,
			&mr.Kind, &mr.Status, &mr.Provider, &mr.Model, &mr.CLISessionID, &mr.WorktreePath,
			&mr.PromptSummary, &mr.ExitCode, &mr.ErrorSummary,
			&mr.TokensIn, &mr.TokensOut, &mr.CacheReadTokens, &mr.CostUSD,
			&mr.StartedAt, &mr.HeartbeatAt, &mr.FinishedAt,
			&mr.IssueKey, &mr.IssueTitle, &mr.IssueStatus,
			&mr.AgentHandle, &mr.AgentAvatarColor, &mr.AgentRole,
		); err != nil {
			return nil, err
		}
		out = append(out, mr)
	}
	return out, rows.Err()
}

// Memory represents a durable project or cross-project engineering lesson.
type Memory struct {
	ID            string `json:"id"`
	ProjectID     string `json:"project_id,omitempty"`
	Scope         string `json:"scope"`
	SourceIssueID string `json:"source_issue_id,omitempty"`
	SourceKind    string `json:"source_kind"`
	Category      string `json:"category"`
	FilePattern   string `json:"file_pattern"`
	ErrorEvidence string `json:"error_evidence"`
	Lesson        string `json:"lesson"`
	Effective     bool   `json:"effective"`
	CreatedAt     string `json:"created_at"`
}

func (s *Store) CreateMemory(ctx context.Context, m Memory) (Memory, error) {
	if m.CreatedAt == "" {
		m.CreatedAt = nowUTC()
	}
	if m.Scope == "" {
		m.Scope = "project"
	}
	if m.SourceKind == "" {
		m.SourceKind = "manual"
	}
	if m.Category == "" {
		m.Category = "general"
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO memories (id, project_id, scope, source_issue_id, source_kind, category, file_pattern, error_evidence, lesson, effective, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, nullStr(m.ProjectID), m.Scope, nullStr(m.SourceIssueID), m.SourceKind,
		m.Category, m.FilePattern, m.ErrorEvidence, m.Lesson, boolToInt(m.Effective), m.CreatedAt,
	)
	if err != nil {
		return Memory{}, err
	}
	return m, nil
}

// ListEffectiveMemories returns effective project-scoped AND globally promoted lessons
// (fixing Shepherd v1's leak where MCP reads missed global lessons and included superseded ones).
func (s *Store) ListEffectiveMemories(ctx context.Context, projectID string, limit int) ([]Memory, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, COALESCE(project_id, ''), scope, COALESCE(source_issue_id, ''),
		       source_kind, category, file_pattern, error_evidence, lesson, effective, created_at
		FROM memories
		WHERE effective = 1 AND (project_id = ? OR scope = 'global')
		ORDER BY created_at DESC LIMIT ?`, projectID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Memory, 0)
	for rows.Next() {
		var m Memory
		var eff int
		if err := rows.Scan(&m.ID, &m.ProjectID, &m.Scope, &m.SourceIssueID, &m.SourceKind,
			&m.Category, &m.FilePattern, &m.ErrorEvidence, &m.Lesson, &eff, &m.CreatedAt); err != nil {
			return nil, err
		}
		m.Effective = eff != 0
		out = append(out, m)
	}
	return out, rows.Err()
}

// SupersedeMemoriesByCategory marks older effective lessons of the same category
// in projectID as ineffective, pointing superseded_by_id to newMemoryID.
func (s *Store) SupersedeMemoriesByCategory(ctx context.Context, projectID, category, newMemoryID string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE memories SET effective = 0, superseded_by_id = ?
		WHERE project_id = ? AND category = ? AND id != ? AND effective = 1`,
		newMemoryID, projectID, category, newMemoryID,
	)
	return err
}

// SetMemoryEffective lets an operator archive or restore a memory lesson.
func (s *Store) SetMemoryEffective(ctx context.Context, memoryID string, effective bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE memories SET effective = ? WHERE id = ?`, boolToInt(effective), memoryID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// PromoteMemoryToGlobal elevates a validated project lesson to global scope.
func (s *Store) PromoteMemoryToGlobal(ctx context.Context, memoryID string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE memories SET scope = 'global' WHERE id = ?`, memoryID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) UpdateProjectAPITokenHash(ctx context.Context, projectID, hash string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE projects SET api_token_hash = ?, updated_at = ? WHERE id = ?`, hash, nowUTC(), projectID)
	return err
}

func (s *Store) GetProjectByAPITokenHash(ctx context.Context, hash string) (Project, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+projectColumns+` FROM projects WHERE api_token_hash = ? AND api_token_hash != ''`, hash)
	p, err := scanProject(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Project{}, ErrNotFound
	}
	return p, err
}

// GetAgentByHandle resolves an agent within a project by handle (case-insensitive).
func (s *Store) GetAgentByHandle(ctx context.Context, projectID, handle string) (Agent, error) {
	var a Agent
	var role, disc string
	var enabled int
	err := s.db.QueryRowContext(ctx, `
		SELECT id, project_id, name, handle, provider, model, cli_command,
		       role, discipline, effort_tier, avatar_color, system_prompt,
		       status, enabled, created_at, updated_at
		FROM agents WHERE project_id = ? AND LOWER(handle) = LOWER(?)`, projectID, handle,
	).Scan(
		&a.ID, &a.ProjectID, &a.Name, &a.Handle, &a.Provider, &a.Model, &a.CLICommand,
		&role, &disc, &a.EffortTier, &a.AvatarColor, &a.SystemPrompt,
		&a.Status, &enabled, &a.CreatedAt, &a.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Agent{}, ErrNotFound
	}
	if err != nil {
		return Agent{}, err
	}
	a.Role = domain.AgentRole(role)
	a.Discipline = domain.Discipline(disc)
	a.Enabled = enabled != 0
	return a, nil
}
