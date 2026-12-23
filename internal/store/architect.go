package store

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
)

// ArchitectToolCall records a concise summary of a tool invoked by the Lead
// Architect during a planning chat turn.
type ArchitectToolCall struct {
	Name  string `json:"name"`
	Input string `json:"input,omitempty"`
}

// ArchitectMessage is one persisted message in a project's Lead Architect chat.
type ArchitectMessage struct {
	ID              string              `json:"id"`
	ProjectID       string              `json:"project_id"`
	Role            string              `json:"role"` // "user" | "assistant" | "system"
	AuthorName      string              `json:"author_name"`
	Content         string              `json:"content"`
	Provider        string              `json:"provider,omitempty"`
	Model           string              `json:"model,omitempty"`
	CLISessionID    string              `json:"cli_session_id,omitempty"`
	TokensIn        int64               `json:"tokens_in,omitempty"`
	TokensOut       int64               `json:"tokens_out,omitempty"`
	CacheReadTokens int64               `json:"cache_read_tokens,omitempty"`
	CostUSD         float64             `json:"cost_usd,omitempty"`
	ToolCalls       []ArchitectToolCall `json:"tool_calls,omitempty"`
	Status          string              `json:"status"` // "running" | "done" | "failed" | "canceled"
	CreatedAt       string              `json:"created_at"`
}

func (s *Store) CreateArchitectMessage(ctx context.Context, m ArchitectMessage) (ArchitectMessage, error) {
	if m.ID == "" {
		m.ID = uuid.NewString()
	}
	if m.Status == "" {
		m.Status = "done"
	}
	if m.CreatedAt == "" {
		m.CreatedAt = nowUTC()
	}
	tcJSON := "[]"
	if len(m.ToolCalls) > 0 {
		if b, err := json.Marshal(m.ToolCalls); err == nil {
			tcJSON = string(b)
		}
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO architect_messages (
			id, project_id, role, author_name, content, provider, model, cli_session_id,
			tokens_in, tokens_out, cache_read_tokens, cost_usd, tool_calls_json, status, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.ProjectID, m.Role, m.AuthorName, m.Content, m.Provider, m.Model, m.CLISessionID,
		m.TokensIn, m.TokensOut, m.CacheReadTokens, m.CostUSD, tcJSON, m.Status, m.CreatedAt,
	)
	if err != nil {
		return ArchitectMessage{}, err
	}
	return m, nil
}

func (s *Store) ListArchitectMessages(ctx context.Context, projectID string, limit int) ([]ArchitectMessage, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, project_id, role, author_name, content, provider, model, cli_session_id,
		       tokens_in, tokens_out, cache_read_tokens, cost_usd, tool_calls_json, status, created_at
		FROM (
			SELECT id, project_id, role, author_name, content, provider, model, cli_session_id,
			       tokens_in, tokens_out, cache_read_tokens, cost_usd, tool_calls_json, status, created_at, rowid
			FROM architect_messages
			WHERE project_id = ?
			ORDER BY created_at DESC, rowid DESC
			LIMIT ?
		) sub
		ORDER BY created_at ASC, rowid ASC`, projectID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ArchitectMessage, 0)
	for rows.Next() {
		var m ArchitectMessage
		var tcRaw string
		if err := rows.Scan(
			&m.ID, &m.ProjectID, &m.Role, &m.AuthorName, &m.Content, &m.Provider, &m.Model, &m.CLISessionID,
			&m.TokensIn, &m.TokensOut, &m.CacheReadTokens, &m.CostUSD, &tcRaw, &m.Status, &m.CreatedAt,
		); err != nil {
			return nil, err
		}
		if tcRaw != "" && tcRaw != "[]" {
			_ = json.Unmarshal([]byte(tcRaw), &m.ToolCalls)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) ClearArchitectMessages(ctx context.Context, projectID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM architect_messages WHERE project_id = ?`, projectID)
	return err
}
