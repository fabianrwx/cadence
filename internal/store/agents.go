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
