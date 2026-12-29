package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/fabianrwx/cadence/internal/domain"
)

// IsBudgetHumanReason reports whether a NeedsHuman reason was caused by a
// budget cap / circuit breaker so raising the budget can safely clear it.
func IsBudgetHumanReason(reason string) bool {
	return strings.Contains(strings.ToLower(reason), "budget")
}

// IssueBudgetChange records an open issue whose budget_usd was updated in bulk.
type IssueBudgetChange struct {
	Issue        Issue
	OldBudgetUSD float64
}

const issueSelectCols = `
	i.id, i.project_id, p.key, COALESCE(i.epic_id, ''), COALESCE(i.parent_issue_id, ''),
	i.number, i.issue_type, i.title, i.description, i.acceptance_criteria_json,
	i.rank, i.discipline, i.story_points, i.priority, i.labels_json,
	i.status, i.merge_state, i.merged_sha, i.ready,
	COALESCE(i.assigned_agent_id, ''), COALESCE(i.recommended_agent_id, ''), i.assigned_by,
	COALESCE(i.reporter_user_id, ''), i.branch_name, i.worktree_path, i.shape_key,
	i.review_rounds, i.heal_attempts, i.needs_human, i.human_reason,
	i.budget_usd, i.cost_usd, i.tokens_in, i.tokens_out,
	i.github_issue_number, i.github_issue_url,
	COALESCE(i.created_by_user_id, ''), i.created_at, i.updated_at, i.completed_at`

func scanIssue(row interface{ Scan(...any) error }) (Issue, error) {
	var iss Issue
	var issueType, discipline, priority, status, mergeState, acJSON, labelsJSON string
	var readyInt, needsHumanInt int
	err := row.Scan(
		&iss.ID, &iss.ProjectID, &iss.ProjectKey, &iss.EpicID, &iss.ParentIssueID,
		&iss.Number, &issueType, &iss.Title, &iss.Description, &acJSON,
		&iss.Rank, &discipline, &iss.StoryPoints, &priority, &labelsJSON,
		&status, &mergeState, &iss.MergedSHA, &readyInt,
		&iss.AssignedAgentID, &iss.RecommendedAgentID, &iss.AssignedBy,
		&iss.ReporterUserID, &iss.BranchName, &iss.WorktreePath, &iss.ShapeKey,
		&iss.ReviewRounds, &iss.HealAttempts, &needsHumanInt, &iss.HumanReason,
		&iss.BudgetUSD, &iss.CostUSD, &iss.TokensIn, &iss.TokensOut,
		&iss.GitHubIssueNumber, &iss.GitHubIssueURL,
		&iss.CreatedByUserID, &iss.CreatedAt, &iss.UpdatedAt, &iss.CompletedAt,
	)
	if err != nil {
		return Issue{}, err
	}
	iss.Key = domain.FormatIssueKey(iss.ProjectKey, iss.Number)
	iss.IssueType = domain.IssueType(issueType)
	iss.Discipline = domain.Discipline(discipline)
	iss.Priority = domain.Priority(priority)
	iss.Status = domain.IssueStatus(status)
	iss.MergeState = domain.MergeState(mergeState)
	iss.AcceptanceCriteria = unmarshalAC(acJSON)
	iss.Labels = unmarshalStringSlice(labelsJSON)
	iss.Ready = readyInt != 0
	iss.NeedsHuman = needsHumanInt != 0
	return iss, nil
}

func (s *Store) CreateIssue(ctx context.Context, iss Issue) (Issue, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Issue{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var projKey string
	var nextNum int64
	var defaultBudget float64
	if err := tx.QueryRowContext(ctx, `
		SELECT key, next_issue_number, default_issue_budget_usd FROM projects WHERE id = ?`,
		iss.ProjectID,
	).Scan(&projKey, &nextNum, &defaultBudget); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Issue{}, ErrNotFound
		}
		return Issue{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE projects SET next_issue_number = ? WHERE id = ?`, nextNum+1, iss.ProjectID); err != nil {
		return Issue{}, err
	}

	var maxRank sql.NullFloat64
	_ = tx.QueryRowContext(ctx, `SELECT MAX(rank) FROM issues WHERE project_id = ? AND status = ?`, iss.ProjectID, string(iss.Status)).Scan(&maxRank)

	now := nowUTC()
	iss.ProjectKey = projKey
	iss.Number = nextNum
	iss.Key = domain.FormatIssueKey(projKey, nextNum)
	if iss.IssueType == "" {
		iss.IssueType = domain.IssueTypeStory
	}
	if iss.Priority == "" {
		iss.Priority = domain.PriorityMedium
	}
	if iss.Status == "" {
		iss.Status = domain.StatusTodo
	}
	if iss.MergeState == "" {
		iss.MergeState = domain.MergeNone
	}
	if iss.Discipline == "" {
		iss.Discipline = domain.SuggestDiscipline(iss.Title, iss.Description)
	}
	if iss.Rank == 0 {
		if maxRank.Valid {
			iss.Rank = maxRank.Float64 + 1000.0
		} else {
			iss.Rank = 1000.0
		}
	}
	if iss.BudgetUSD <= 0 {
		iss.BudgetUSD = defaultBudget
	}
	if iss.BranchName == "" {
		iss.BranchName = domain.IssueBranchName(projKey, iss.Number, iss.Title)
	}
	iss.CreatedAt = now
	iss.UpdatedAt = now

	_, err = tx.ExecContext(ctx, `
		INSERT INTO issues (
			id, project_id, epic_id, parent_issue_id, number, issue_type, title, description,
			acceptance_criteria_json, rank, discipline, story_points, priority, labels_json,
			status, merge_state, merged_sha, ready, assigned_agent_id, recommended_agent_id,
			assigned_by, reporter_user_id, branch_name, worktree_path, shape_key,
			review_rounds, heal_attempts, needs_human, human_reason,
			budget_usd, cost_usd, tokens_in, tokens_out,
			github_issue_number, github_issue_url,
			created_by_user_id, created_at, updated_at, completed_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		iss.ID, iss.ProjectID, nullStr(iss.EpicID), nullStr(iss.ParentIssueID), iss.Number,
		string(iss.IssueType), iss.Title, iss.Description, marshalAC(iss.AcceptanceCriteria),
		iss.Rank, string(iss.Discipline), iss.StoryPoints, string(iss.Priority), marshalStringSlice(iss.Labels),
		string(iss.Status), string(iss.MergeState), iss.MergedSHA, boolToInt(iss.Ready),
		nullStr(iss.AssignedAgentID), nullStr(iss.RecommendedAgentID), iss.AssignedBy,
		nullStr(iss.ReporterUserID), iss.BranchName, iss.WorktreePath, iss.ShapeKey,
		iss.ReviewRounds, iss.HealAttempts, boolToInt(iss.NeedsHuman), iss.HumanReason,
		iss.BudgetUSD, iss.CostUSD, iss.TokensIn, iss.TokensOut,
		iss.GitHubIssueNumber, iss.GitHubIssueURL,
		nullStr(iss.CreatedByUserID), iss.CreatedAt, iss.UpdatedAt, iss.CompletedAt,
	)
	if err != nil {
		return Issue{}, fmt.Errorf("store: insert issue: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Issue{}, err
	}
	return iss, nil
}

func (s *Store) ListIssues(ctx context.Context, projectID string) ([]Issue, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+issueSelectCols+`
		FROM issues i
		JOIN projects p ON p.id = i.project_id
		WHERE i.project_id = ?
		ORDER BY i.rank ASC, i.number ASC`, projectID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Issue, 0)
	for rows.Next() {
		iss, err := scanIssue(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, iss)
	}
	return out, rows.Err()
}

func (s *Store) GetIssue(ctx context.Context, projectID, issueIDOrKey string) (Issue, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT `+issueSelectCols+`
		FROM issues i
		JOIN projects p ON p.id = i.project_id
		WHERE i.project_id = ? AND (i.id = ? OR UPPER(p.key || '-' || i.number) = UPPER(?))`,
		projectID, issueIDOrKey, issueIDOrKey,
	)
	iss, err := scanIssue(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Issue{}, ErrNotFound
	}
	return iss, err
}

// UpdateIssue persists full editable issue fields. If expectedStatus != "", it
// enforces a compare-and-swap (CAS) check on status.
func (s *Store) UpdateIssue(ctx context.Context, iss Issue, expectedStatus domain.IssueStatus) (Issue, error) {
	iss.UpdatedAt = nowUTC()
	if iss.Status == domain.StatusDone && iss.CompletedAt == "" {
		iss.CompletedAt = iss.UpdatedAt
	}
	query := `
		UPDATE issues SET
			epic_id = ?, parent_issue_id = ?, issue_type = ?, title = ?, description = ?,
			acceptance_criteria_json = ?, rank = ?, discipline = ?, story_points = ?, priority = ?,
			labels_json = ?, status = ?, merge_state = ?, merged_sha = ?, ready = ?,
			assigned_agent_id = ?, recommended_agent_id = ?, assigned_by = ?,
			branch_name = ?, worktree_path = ?, shape_key = ?,
			review_rounds = ?, heal_attempts = ?, needs_human = ?, human_reason = ?,
			budget_usd = ?, cost_usd = ?, tokens_in = ?, tokens_out = ?,
			updated_at = ?, completed_at = ?
		WHERE id = ? AND project_id = ?`
	args := []any{
		nullStr(iss.EpicID), nullStr(iss.ParentIssueID), string(iss.IssueType), iss.Title, iss.Description,
		marshalAC(iss.AcceptanceCriteria), iss.Rank, string(iss.Discipline), iss.StoryPoints, string(iss.Priority),
		marshalStringSlice(iss.Labels), string(iss.Status), string(iss.MergeState), iss.MergedSHA, boolToInt(iss.Ready),
		nullStr(iss.AssignedAgentID), nullStr(iss.RecommendedAgentID), iss.AssignedBy,
		iss.BranchName, iss.WorktreePath, iss.ShapeKey,
		iss.ReviewRounds, iss.HealAttempts, boolToInt(iss.NeedsHuman), iss.HumanReason,
		iss.BudgetUSD, iss.CostUSD, iss.TokensIn, iss.TokensOut,
		iss.UpdatedAt, iss.CompletedAt, iss.ID, iss.ProjectID,
	}
	if expectedStatus != "" {
		query += ` AND status = ?`
		args = append(args, string(expectedStatus))
	}

	res, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return Issue{}, fmt.Errorf("store: update issue: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if expectedStatus != "" {
			return Issue{}, ErrConflict
		}
		return Issue{}, ErrNotFound
	}
	return iss, nil
}

func (s *Store) DeleteIssue(ctx context.Context, projectID, issueID string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM issues WHERE id = ? AND project_id = ?`, issueID, projectID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateOpenIssueBudgets updates budget_usd on every non-done issue in projectID
// inside a single short transaction. If an updated issue was paused solely due
// to a budget cap and the new budget exceeds its current spend, NeedsHuman is
// cleared automatically.
func (s *Store) UpdateOpenIssueBudgets(ctx context.Context, projectID string, budgetUSD float64) ([]IssueBudgetChange, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("store: begin update open issue budgets: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(ctx, `
		SELECT `+issueSelectCols+`
		FROM issues i
		JOIN projects p ON p.id = i.project_id
		WHERE i.project_id = ? AND i.status != ?
		ORDER BY i.number ASC`,
		projectID, string(domain.StatusDone),
	)
	if err != nil {
		return nil, fmt.Errorf("store: list open issues for budget update: %w", err)
	}
	var openIssues []Issue
	for rows.Next() {
		iss, err := scanIssue(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		openIssues = append(openIssues, iss)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	now := nowUTC()
	var updated []IssueBudgetChange
	for _, iss := range openIssues {
		clearHuman := iss.NeedsHuman && IsBudgetHumanReason(iss.HumanReason) && budgetUSD > iss.CostUSD
		if iss.BudgetUSD == budgetUSD && !clearHuman {
			continue
		}
		oldBudget := iss.BudgetUSD
		iss.BudgetUSD = budgetUSD
		iss.UpdatedAt = now
		if clearHuman {
			iss.NeedsHuman = false
			iss.HumanReason = ""
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE issues
			SET budget_usd = ?, needs_human = ?, human_reason = ?, updated_at = ?
			WHERE id = ? AND project_id = ?`,
			iss.BudgetUSD, boolToInt(iss.NeedsHuman), iss.HumanReason, iss.UpdatedAt, iss.ID, projectID,
		); err != nil {
			return nil, fmt.Errorf("store: update issue %s budget: %w", iss.Key, err)
		}
		updated = append(updated, IssueBudgetChange{Issue: iss, OldBudgetUSD: oldBudget})
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("store: commit update open issue budgets: %w", err)
	}
	return updated, nil
}

// --- Dependencies ---

func (s *Store) ListProjectDependencies(ctx context.Context, projectID string) ([]IssueDependency, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT issue_id, depends_on_issue_id, project_id, link_type, created_at
		FROM issue_dependencies WHERE project_id = ? ORDER BY created_at ASC`, projectID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]IssueDependency, 0)
	for rows.Next() {
		var d IssueDependency
		if err := rows.Scan(&d.IssueID, &d.DependsOnIssueID, &d.ProjectID, &d.LinkType, &d.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) AddDependency(ctx context.Context, dep IssueDependency) error {
	if dep.LinkType == "" {
		dep.LinkType = "blocks"
	}
	if dep.CreatedAt == "" {
		dep.CreatedAt = nowUTC()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO issue_dependencies (issue_id, depends_on_issue_id, project_id, link_type, created_at)
		VALUES (?, ?, ?, ?, ?)`,
		dep.IssueID, dep.DependsOnIssueID, dep.ProjectID, dep.LinkType, dep.CreatedAt,
	)
	return err
}

func (s *Store) RemoveDependency(ctx context.Context, projectID, issueID, dependsOnID string) error {
	_, err := s.db.ExecContext(ctx, `
		DELETE FROM issue_dependencies WHERE project_id = ? AND issue_id = ? AND depends_on_issue_id = ?`,
		projectID, issueID, dependsOnID,
	)
	return err
}

// --- Comments & History ---

func (s *Store) CreateComment(ctx context.Context, c IssueComment) (IssueComment, error) {
	now := nowUTC()
	if c.Kind == "" {
		c.Kind = domain.CommentRegular
	}
	c.CreatedAt = now
	c.UpdatedAt = now
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO issue_comments (
			id, project_id, issue_id, author_user_id, author_agent_id,
			kind, body, mentions_json, file_path, line_number, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.ID, c.ProjectID, c.IssueID, nullStr(c.AuthorUserID), nullStr(c.AuthorAgentID),
		string(c.Kind), c.Body, marshalStringSlice(c.Mentions), c.FilePath, c.LineNumber, c.CreatedAt, c.UpdatedAt,
	)
	if err != nil {
		return IssueComment{}, err
	}
	return c, nil
}

func (s *Store) ListComments(ctx context.Context, issueID string) ([]IssueComment, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT c.id, c.project_id, c.issue_id,
		       COALESCE(c.author_user_id, ''), COALESCE(c.author_agent_id, ''),
		       COALESCE(u.display_name, a.name, 'System') AS author_name,
		       CASE
		         WHEN c.author_user_id IS NOT NULL THEN 'user'
		         WHEN c.author_agent_id IS NOT NULL THEN 'agent'
		         ELSE 'system'
		       END AS author_kind,
		       COALESCE(a.avatar_color, '') AS author_color,
		       c.kind, c.body, c.mentions_json, c.file_path, c.line_number, c.created_at, c.updated_at
		FROM issue_comments c
		LEFT JOIN users u ON u.id = c.author_user_id
		LEFT JOIN agents a ON a.id = c.author_agent_id
		WHERE c.issue_id = ?
		ORDER BY c.created_at ASC`, issueID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]IssueComment, 0)
	for rows.Next() {
		var c IssueComment
		var kind, mentionsJSON string
		if err := rows.Scan(
			&c.ID, &c.ProjectID, &c.IssueID,
			&c.AuthorUserID, &c.AuthorAgentID,
			&c.AuthorName, &c.AuthorKind, &c.AuthorColor,
			&kind, &c.Body, &mentionsJSON, &c.FilePath, &c.LineNumber, &c.CreatedAt, &c.UpdatedAt,
		); err != nil {
			return nil, err
		}
		c.Kind = domain.CommentKind(kind)
		c.Mentions = unmarshalStringSlice(mentionsJSON)
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) RecordHistory(ctx context.Context, h IssueHistory) error {
	if h.CreatedAt == "" {
		h.CreatedAt = nowUTC()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO issue_history (id, project_id, issue_id, actor_user_id, actor_agent_id, field, old_value, new_value, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		h.ID, h.ProjectID, h.IssueID, nullStr(h.ActorUserID), nullStr(h.ActorAgentID),
		h.Field, h.OldValue, h.NewValue, h.CreatedAt,
	)
	return err
}

func (s *Store) ListHistory(ctx context.Context, issueID string) ([]IssueHistory, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT h.id, h.project_id, h.issue_id,
		       COALESCE(h.actor_user_id, ''), COALESCE(h.actor_agent_id, ''),
		       COALESCE(u.display_name, a.name, 'System') AS actor_name,
		       h.field, h.old_value, h.new_value, h.created_at
		FROM issue_history h
		LEFT JOIN users u ON u.id = h.actor_user_id
		LEFT JOIN agents a ON a.id = h.actor_agent_id
		WHERE h.issue_id = ?
		ORDER BY h.created_at DESC`, issueID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]IssueHistory, 0)
	for rows.Next() {
		var h IssueHistory
		if err := rows.Scan(
			&h.ID, &h.ProjectID, &h.IssueID,
			&h.ActorUserID, &h.ActorAgentID, &h.ActorName,
			&h.Field, &h.OldValue, &h.NewValue, &h.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (s *Store) GetIssueByGitHubNumber(ctx context.Context, projectID string, ghNumber int) (Issue, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT `+issueSelectCols+`
		FROM issues i
		JOIN projects p ON p.id = i.project_id
		WHERE i.project_id = ? AND i.github_issue_number = ?`,
		projectID, ghNumber,
	)
	iss, err := scanIssue(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Issue{}, ErrNotFound
	}
	return iss, err
}

// MarkGitHubFeedbackProcessed atomically records an external GitHub PR review
// or inline comment ID using INSERT OR IGNORE, returning true only on first sight.
func (s *Store) MarkGitHubFeedbackProcessed(ctx context.Context, projectID, externalID, kind, issueID string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO github_synced_feedback (project_id, external_id, kind, issue_id, created_at)
		VALUES (?, ?, ?, ?, ?)`,
		projectID, externalID, kind, nullStr(issueID), nowUTC(),
	)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}
