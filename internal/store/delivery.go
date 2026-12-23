package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/fabianrwx/cadence/internal/domain"
)

// StoryOutcome records immutable delivery telemetry for Fleet Intelligence.
type StoryOutcome struct {
	ID             string  `json:"id"`
	ProjectID      string  `json:"project_id"`
	IssueID        string  `json:"issue_id"`
	AgentProvider  string  `json:"agent_provider"`
	AgentModel     string  `json:"agent_model"`
	Discipline     string  `json:"discipline"`
	StoryPoints    int     `json:"story_points"`
	ShapeKey       string  `json:"shape_key"`
	TerminalStatus string  `json:"terminal_status"`
	FirstPassClean bool    `json:"first_pass_clean"`
	ReviewRounds   int     `json:"review_rounds"`
	HealAttempts   int     `json:"heal_attempts"`
	TokensTotal    int64   `json:"tokens_total"`
	CostUSD        float64 `json:"cost_usd"`
	DurationSec    int64   `json:"duration_sec"`
	RecordedAt     string  `json:"recorded_at"`
}

// PreviewAnnotation stores a real visual review pin on a live preview.
type PreviewAnnotation struct {
	ID           string  `json:"id"`
	ProjectID    string  `json:"project_id"`
	IssueID      string  `json:"issue_id"`
	AuthorUserID string  `json:"author_user_id,omitempty"`
	Viewport     string  `json:"viewport"`
	XPct         float64 `json:"x_pct"`
	YPct         float64 `json:"y_pct"`
	URLPath      string  `json:"url_path"`
	Selector     string  `json:"selector"`
	Note         string  `json:"note"`
	Resolved     bool    `json:"resolved"`
	CreatedAt    string  `json:"created_at"`
}

// RequeueInterruptedMerges recovers issues left in merge_state='merging' across a crash.
func (s *Store) RequeueInterruptedMerges(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `
		UPDATE issues SET merge_state = 'queued', status = 'approved', updated_at = ?
		WHERE merge_state = 'merging'`, nowUTC(),
	)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// ClaimNextQueuedMerge atomically claims the oldest queued merge for projectID via CAS.
func (s *Store) ClaimNextQueuedMerge(ctx context.Context, projectID string) (Issue, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Issue{}, false, err
	}
	defer func() { _ = tx.Rollback() }()

	var issueID string
	err = tx.QueryRowContext(ctx, `
		SELECT id FROM issues
		WHERE project_id = ? AND merge_state = 'queued'
		ORDER BY updated_at ASC, number ASC LIMIT 1`, projectID,
	).Scan(&issueID)
	if errors.Is(err, sql.ErrNoRows) {
		return Issue{}, false, nil
	}
	if err != nil {
		return Issue{}, false, err
	}

	now := nowUTC()
	res, err := tx.ExecContext(ctx, `
		UPDATE issues SET merge_state = 'merging', status = 'merging', updated_at = ?
		WHERE id = ? AND merge_state = 'queued'`, now, issueID,
	)
	if err != nil {
		return Issue{}, false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Issue{}, false, nil
	}
	if err := tx.Commit(); err != nil {
		return Issue{}, false, err
	}

	iss, err := s.GetIssue(ctx, projectID, issueID)
	if err != nil {
		return Issue{}, false, err
	}
	return iss, true, nil
}

// UpdateEpicIntegration persists PR and finalization state on an epic.
func (s *Store) UpdateEpicIntegration(ctx context.Context, projectID, epicID, status string, prNum int, prURL, prState, finalizedAt, finalizeErr string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE epics SET
			status = ?, pr_number = ?, pr_url = ?, pr_state = ?,
			finalized_at = ?, finalize_error = ?, updated_at = ?
		WHERE id = ? AND project_id = ?`,
		status, prNum, prURL, prState, finalizedAt, finalizeErr, nowUTC(), epicID, projectID,
	)
	return err
}

// RecordStoryOutcome inserts an idempotent outcome row per (issue_id, terminal_status).
func (s *Store) RecordStoryOutcome(ctx context.Context, o StoryOutcome) error {
	if o.RecordedAt == "" {
		o.RecordedAt = nowUTC()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO story_outcomes (
			id, project_id, issue_id, agent_provider, agent_model, discipline, story_points,
			shape_key, terminal_status, first_pass_clean, review_rounds, heal_attempts,
			tokens_total, cost_usd, duration_sec, recorded_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		o.ID, o.ProjectID, o.IssueID, o.AgentProvider, o.AgentModel, o.Discipline, o.StoryPoints,
		o.ShapeKey, o.TerminalStatus, boolToInt(o.FirstPassClean), o.ReviewRounds, o.HealAttempts,
		o.TokensTotal, o.CostUSD, o.DurationSec, o.RecordedAt,
	)
	return err
}

// SyncStoryOutcomeTelemetry reconciles final rolled-up token/cost totals onto
// a completed issue's story_outcomes row when an in-flight QA review run
// finishes exiting shortly after the issue merged.
func (s *Store) SyncStoryOutcomeTelemetry(ctx context.Context, issueID string, tokensTotal int64, costUSD float64) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE story_outcomes
		SET tokens_total = MAX(tokens_total, ?),
		    cost_usd = MAX(cost_usd, ?)
		WHERE issue_id = ? AND terminal_status = 'done'`,
		tokensTotal, costUSD, issueID,
	)
	return err
}

func (s *Store) ListStoryOutcomes(ctx context.Context, projectID string) ([]StoryOutcome, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, project_id, issue_id, agent_provider, agent_model, discipline, story_points,
		       shape_key, terminal_status, first_pass_clean, review_rounds, heal_attempts,
		       tokens_total, cost_usd, duration_sec, recorded_at
		FROM story_outcomes WHERE project_id = ? ORDER BY recorded_at DESC`, projectID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]StoryOutcome, 0)
	for rows.Next() {
		var o StoryOutcome
		var clean int
		if err := rows.Scan(
			&o.ID, &o.ProjectID, &o.IssueID, &o.AgentProvider, &o.AgentModel, &o.Discipline, &o.StoryPoints,
			&o.ShapeKey, &o.TerminalStatus, &clean, &o.ReviewRounds, &o.HealAttempts,
			&o.TokensTotal, &o.CostUSD, &o.DurationSec, &o.RecordedAt,
		); err != nil {
			return nil, err
		}
		o.FirstPassClean = clean != 0
		out = append(out, o)
	}
	return out, rows.Err()
}

// --- Preview Annotations ---

func (s *Store) CreatePreviewAnnotation(ctx context.Context, a PreviewAnnotation) (PreviewAnnotation, error) {
	if a.CreatedAt == "" {
		a.CreatedAt = nowUTC()
	}
	if a.Viewport == "" {
		a.Viewport = "desktop"
	}
	if a.URLPath == "" {
		a.URLPath = "/"
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO preview_annotations (id, project_id, issue_id, author_user_id, viewport, x_pct, y_pct, url_path, selector, note, resolved, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.ProjectID, a.IssueID, nullStr(a.AuthorUserID), a.Viewport, a.XPct, a.YPct, a.URLPath, a.Selector, a.Note, boolToInt(a.Resolved), a.CreatedAt,
	)
	if err != nil {
		return PreviewAnnotation{}, err
	}
	return a, nil
}

func (s *Store) ListPreviewAnnotations(ctx context.Context, issueID string) ([]PreviewAnnotation, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, project_id, issue_id, COALESCE(author_user_id, ''), viewport, x_pct, y_pct, url_path, selector, note, resolved, created_at
		FROM preview_annotations WHERE issue_id = ? ORDER BY created_at ASC`, issueID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]PreviewAnnotation, 0)
	for rows.Next() {
		var a PreviewAnnotation
		var resolved int
		if err := rows.Scan(&a.ID, &a.ProjectID, &a.IssueID, &a.AuthorUserID, &a.Viewport, &a.XPct, &a.YPct, &a.URLPath, &a.Selector, &a.Note, &resolved, &a.CreatedAt); err != nil {
			return nil, err
		}
		a.Resolved = resolved != 0
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) SetPreviewAnnotationResolved(ctx context.Context, projectID, annotationID string, resolved bool) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE preview_annotations SET resolved = ? WHERE id = ? AND project_id = ?`,
		boolToInt(resolved), annotationID, projectID,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeletePreviewAnnotation(ctx context.Context, projectID, annotationID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM preview_annotations WHERE id = ? AND project_id = ?`, annotationID, projectID)
	return err
}

// Helper for reconciler checks.
func IsEpicComplete(issues []Issue, epicID string) bool {
	total := 0
	for _, iss := range issues {
		if iss.EpicID != epicID || iss.Status == domain.StatusCanceled {
			continue
		}
		total++
		if iss.Status != domain.StatusDone {
			return false
		}
	}
	return total > 0
}
