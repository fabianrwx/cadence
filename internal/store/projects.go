package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/fabianrwx/cadence/internal/domain"
)

// --- Users & Sessions ---

func (s *Store) CreateUser(ctx context.Context, u User) (User, error) {
	if u.CreatedAt == "" {
		u.CreatedAt = nowUTC()
	}
	if u.Role == "" {
		u.Role = "admin"
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO users (id, username, display_name, email, avatar_initials, password_hash, role, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		u.ID, u.Username, u.DisplayName, u.Email, u.AvatarInitials, u.PasswordHash, u.Role, u.CreatedAt,
	)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return User{}, fmt.Errorf("%w: username already exists", ErrConflict)
		}
		return User{}, fmt.Errorf("store: create user: %w", err)
	}
	return u, nil
}

// CreateInitialAdminUser atomically creates the very first password-authenticated
// admin user only when no password-authenticated users exist yet (ignoring any
// passwordless "local" user from prior local-mode runs).
func (s *Store) CreateInitialAdminUser(ctx context.Context, u User) (User, error) {
	if u.CreatedAt == "" {
		u.CreatedAt = nowUTC()
	}
	u.Role = "admin"

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return User{}, fmt.Errorf("store: begin initial admin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE password_hash != ''`).Scan(&count); err != nil {
		return User{}, fmt.Errorf("store: count password users: %w", err)
	}
	if count > 0 {
		return User{}, fmt.Errorf("%w: initial setup already completed", ErrConflict)
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO users (id, username, display_name, email, avatar_initials, password_hash, role, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		u.ID, u.Username, u.DisplayName, u.Email, u.AvatarInitials, u.PasswordHash, u.Role, u.CreatedAt,
	); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return User{}, fmt.Errorf("%w: username already exists", ErrConflict)
		}
		return User{}, fmt.Errorf("store: insert initial admin: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return User{}, fmt.Errorf("store: commit initial admin: %w", err)
	}
	return u, nil
}

func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, username, display_name, email, avatar_initials, password_hash, role, created_at
		FROM users ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]User, 0)
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Email, &u.AvatarInitials, &u.PasswordHash, &u.Role, &u.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) DeleteUser(ctx context.Context, userID string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) CountAdmins(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE role = 'admin'`).Scan(&n)
	return n, err
}

func (s *Store) UpdateUserPasswordHash(ctx context.Context, userID, passwordHash string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE id = ?`, passwordHash, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) UpdateUserRole(ctx context.Context, userID, role string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE users SET role = ? WHERE id = ?`, role, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteUserSessionsExcept(ctx context.Context, userID, keepTokenHash string) error {
	if keepTokenHash == "" {
		_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID)
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ? AND token_hash != ?`, userID, keepTokenHash)
	return err
}

// --- User Invites ---

func (s *Store) CreateUserInvite(ctx context.Context, inv UserInvite) (UserInvite, error) {
	if inv.CreatedAt == "" {
		inv.CreatedAt = nowUTC()
	}
	if inv.Role == "" {
		inv.Role = "member"
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO user_invites (id, token_hash, email, role, created_by_user_id, expires_at, used_at, used_by_user_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		inv.ID, inv.TokenHash, inv.Email, inv.Role, nullStr(inv.CreatedByUserID), inv.ExpiresAt, inv.UsedAt, nullStr(inv.UsedByUserID), inv.CreatedAt,
	)
	if err != nil {
		return UserInvite{}, fmt.Errorf("store: create user invite: %w", err)
	}
	return inv, nil
}

func (s *Store) ListUserInvites(ctx context.Context) ([]UserInvite, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, token_hash, email, role, COALESCE(created_by_user_id, ''), expires_at, used_at, COALESCE(used_by_user_id, ''), created_at
		FROM user_invites ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]UserInvite, 0)
	for rows.Next() {
		var inv UserInvite
		if err := rows.Scan(&inv.ID, &inv.TokenHash, &inv.Email, &inv.Role, &inv.CreatedByUserID, &inv.ExpiresAt, &inv.UsedAt, &inv.UsedByUserID, &inv.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, inv)
	}
	return out, rows.Err()
}

func (s *Store) GetPendingInviteByTokenHash(ctx context.Context, tokenHash string) (UserInvite, error) {
	var inv UserInvite
	err := s.db.QueryRowContext(ctx, `
		SELECT id, token_hash, email, role, COALESCE(created_by_user_id, ''), expires_at, used_at, COALESCE(used_by_user_id, ''), created_at
		FROM user_invites
		WHERE token_hash = ? AND used_at = '' AND expires_at > ?`,
		tokenHash, nowUTC(),
	).Scan(&inv.ID, &inv.TokenHash, &inv.Email, &inv.Role, &inv.CreatedByUserID, &inv.ExpiresAt, &inv.UsedAt, &inv.UsedByUserID, &inv.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return UserInvite{}, ErrNotFound
	}
	return inv, err
}

func (s *Store) DeleteUserInvite(ctx context.Context, inviteID string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM user_invites WHERE id = ?`, inviteID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ConsumeInviteAndCreateUser atomically validates an unused, unexpired invite,
// creates the user with the invite's role, and marks the invite consumed in a
// single short SQLite transaction.
func (s *Store) ConsumeInviteAndCreateUser(ctx context.Context, tokenHash string, u User) (User, error) {
	now := nowUTC()
	if u.CreatedAt == "" {
		u.CreatedAt = now
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return User{}, fmt.Errorf("store: begin invite accept tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var inviteID, inviteRole, inviteEmail string
	err = tx.QueryRowContext(ctx, `
		SELECT id, role, email FROM user_invites
		WHERE token_hash = ? AND used_at = '' AND expires_at > ?`,
		tokenHash, now,
	).Scan(&inviteID, &inviteRole, &inviteEmail)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("store: lookup invite: %w", err)
	}

	u.Role = inviteRole
	if u.Email == "" && inviteEmail != "" {
		u.Email = inviteEmail
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO users (id, username, display_name, email, avatar_initials, password_hash, role, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		u.ID, u.Username, u.DisplayName, u.Email, u.AvatarInitials, u.PasswordHash, u.Role, u.CreatedAt,
	); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return User{}, fmt.Errorf("%w: username already exists", ErrConflict)
		}
		return User{}, fmt.Errorf("store: insert invited user: %w", err)
	}

	res, err := tx.ExecContext(ctx, `
		UPDATE user_invites SET used_at = ?, used_by_user_id = ?
		WHERE id = ? AND used_at = ''`,
		now, u.ID, inviteID,
	)
	if err != nil {
		return User{}, fmt.Errorf("store: mark invite consumed: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return User{}, fmt.Errorf("%w: invite already used", ErrConflict)
	}

	if err := tx.Commit(); err != nil {
		return User{}, fmt.Errorf("store: commit invite accept: %w", err)
	}
	return u, nil
}

func (s *Store) GetUserByUsername(ctx context.Context, username string) (User, error) {
	var u User
	err := s.db.QueryRowContext(ctx, `
		SELECT id, username, display_name, email, avatar_initials, password_hash, role, created_at
		FROM users WHERE username = ?`, username,
	).Scan(&u.ID, &u.Username, &u.DisplayName, &u.Email, &u.AvatarInitials, &u.PasswordHash, &u.Role, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

func (s *Store) GetUserByID(ctx context.Context, id string) (User, error) {
	var u User
	err := s.db.QueryRowContext(ctx, `
		SELECT id, username, display_name, email, avatar_initials, password_hash, role, created_at
		FROM users WHERE id = ?`, id,
	).Scan(&u.ID, &u.Username, &u.DisplayName, &u.Email, &u.AvatarInitials, &u.PasswordHash, &u.Role, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

func (s *Store) CountPasswordUsers(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE password_hash != ''`).Scan(&n)
	return n, err
}

func (s *Store) CreateSession(ctx context.Context, sess Session) error {
	if sess.CreatedAt == "" {
		sess.CreatedAt = nowUTC()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO sessions (token_hash, user_id, expires_at, created_at)
		VALUES (?, ?, ?, ?)`,
		sess.TokenHash, sess.UserID, sess.ExpiresAt, sess.CreatedAt,
	)
	return err
}

func (s *Store) GetValidSessionUser(ctx context.Context, tokenHash string) (User, error) {
	var u User
	err := s.db.QueryRowContext(ctx, `
		SELECT u.id, u.username, u.display_name, u.email, u.avatar_initials, u.password_hash, u.role, u.created_at
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ? AND s.expires_at > ?`, tokenHash, nowUTC(),
	).Scan(&u.ID, &u.Username, &u.DisplayName, &u.Email, &u.AvatarInitials, &u.PasswordHash, &u.Role, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
	return err
}

func (s *Store) PruneExpiredSessions(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, nowUTC())
	return err
}

// --- Projects ---

func scanProject(row interface{ Scan(...any) error }) (Project, error) {
	var p Project
	var stackJSON, hostsJSON, globsJSON, webhookEventsJSON, autonomy string
	var preQAGate, ghSync int
	err := row.Scan(
		&p.ID, &p.Key, &p.Slug, &p.Name, &p.Description, &p.RootDir, &p.DefaultBranch,
		&stackJSON, &p.APITokenHash, &p.RepoURL, &p.GitUsername, &p.GitCredentialEncrypted,
		&hostsJSON, &autonomy, &p.MaxConcurrentRuns, &p.MaxReworkRounds, &p.MaxHealAttempts,
		&globsJSON, &p.TestCommand, &p.PreviewCommand, &preQAGate,
		&ghSync, &p.GitHubSyncLabel, &p.GitHubLastSyncedAt,
		&p.WebhookURL, &p.WebhookSecretEncrypted, &webhookEventsJSON,
		&p.BudgetLimitUSD, &p.DefaultIssueBudgetUSD,
		&p.NextIssueNumber, &p.NextEpicNumber, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		return Project{}, err
	}
	p.Stack = unmarshalStringSlice(stackJSON)
	p.AllowedHosts = unmarshalStringSlice(hostsJSON)
	p.ProtectedGlobs = unmarshalStringSlice(globsJSON)
	p.WebhookEvents = unmarshalStringSlice(webhookEventsJSON)
	p.AutonomyMode = domain.AutonomyMode(autonomy)
	p.PreQAGateEnabled = preQAGate != 0
	p.GitHubSyncEnabled = ghSync != 0
	p.HasGitCredential = p.GitCredentialEncrypted != ""
	p.HasWebhookSecret = p.WebhookSecretEncrypted != ""
	return p, nil
}

const projectColumns = `
	id, key, slug, name, description, root_dir, default_branch,
	stack_json, api_token_hash, repo_url, git_username, git_credential_encrypted,
	allowed_hosts_json, autonomy_mode, max_concurrent_runs, max_rework_rounds, max_heal_attempts,
	protected_globs_json, test_command, preview_command, pre_qa_gate_enabled,
	github_sync_enabled, github_sync_label, github_last_synced_at,
	webhook_url, webhook_secret_encrypted, webhook_events_json,
	budget_limit_usd, default_issue_budget_usd,
	next_issue_number, next_epic_number, created_at, updated_at`

func (s *Store) CreateProject(ctx context.Context, p Project) (Project, error) {
	now := nowUTC()
	if p.CreatedAt == "" {
		p.CreatedAt = now
	}
	p.UpdatedAt = now
	if p.DefaultBranch == "" {
		p.DefaultBranch = "main"
	}
	if p.AutonomyMode == "" {
		p.AutonomyMode = domain.AutonomyRiskGated
	}
	if p.MaxConcurrentRuns <= 0 {
		p.MaxConcurrentRuns = 2
	}
	if p.MaxReworkRounds <= 0 {
		p.MaxReworkRounds = 3
	}
	if p.MaxHealAttempts <= 0 {
		p.MaxHealAttempts = 2
	}
	if p.BudgetLimitUSD <= 0 {
		p.BudgetLimitUSD = 50.0
	}
	if p.DefaultIssueBudgetUSD <= 0 {
		p.DefaultIssueBudgetUSD = 5.0
	}
	if p.NextIssueNumber <= 0 {
		p.NextIssueNumber = 1
	}
	if p.NextEpicNumber <= 0 {
		p.NextEpicNumber = 1
	}
	if p.GitHubSyncLabel == "" {
		p.GitHubSyncLabel = "cadence"
	}
	if len(p.WebhookEvents) == 0 {
		p.WebhookEvents = []string{"needs_human", "merge_failed", "epic_pr_opened", "budget_alert"}
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO projects (`+projectColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.ID, p.Key, p.Slug, p.Name, p.Description, p.RootDir, p.DefaultBranch,
		marshalStringSlice(p.Stack), p.APITokenHash, p.RepoURL, p.GitUsername, p.GitCredentialEncrypted,
		marshalStringSlice(p.AllowedHosts), string(p.AutonomyMode), p.MaxConcurrentRuns, p.MaxReworkRounds, p.MaxHealAttempts,
		marshalStringSlice(p.ProtectedGlobs), p.TestCommand, p.PreviewCommand, boolToInt(p.PreQAGateEnabled),
		boolToInt(p.GitHubSyncEnabled), p.GitHubSyncLabel, p.GitHubLastSyncedAt,
		p.WebhookURL, p.WebhookSecretEncrypted, marshalStringSlice(p.WebhookEvents),
		p.BudgetLimitUSD, p.DefaultIssueBudgetUSD,
		p.NextIssueNumber, p.NextEpicNumber, p.CreatedAt, p.UpdatedAt,
	)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return Project{}, fmt.Errorf("%w: project key or slug already exists", ErrConflict)
		}
		return Project{}, fmt.Errorf("store: create project: %w", err)
	}
	p.HasGitCredential = p.GitCredentialEncrypted != ""
	p.HasWebhookSecret = p.WebhookSecretEncrypted != ""
	return p, nil
}

func (s *Store) ListProjects(ctx context.Context) ([]Project, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+projectColumns+` FROM projects ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Project, 0)
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) GetProjectByKeyOrID(ctx context.Context, keyOrID string) (Project, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT `+projectColumns+` FROM projects WHERE id = ? OR UPPER(key) = UPPER(?) OR slug = ?`,
		keyOrID, keyOrID, keyOrID,
	)
	p, err := scanProject(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Project{}, ErrNotFound
	}
	return p, err
}

func (s *Store) UpdateProject(ctx context.Context, p Project) (Project, error) {
	p.UpdatedAt = nowUTC()
	res, err := s.db.ExecContext(ctx, `
		UPDATE projects SET
			name = ?, description = ?, root_dir = ?, default_branch = ?, stack_json = ?,
			repo_url = ?, git_username = ?, git_credential_encrypted = ?, allowed_hosts_json = ?,
			autonomy_mode = ?, max_concurrent_runs = ?, max_rework_rounds = ?, max_heal_attempts = ?,
			protected_globs_json = ?, test_command = ?, preview_command = ?, pre_qa_gate_enabled = ?,
			github_sync_enabled = ?, github_sync_label = ?, github_last_synced_at = ?,
			webhook_url = ?, webhook_secret_encrypted = ?, webhook_events_json = ?,
			budget_limit_usd = ?, default_issue_budget_usd = ?, updated_at = ?
		WHERE id = ?`,
		p.Name, p.Description, p.RootDir, p.DefaultBranch, marshalStringSlice(p.Stack),
		p.RepoURL, p.GitUsername, p.GitCredentialEncrypted, marshalStringSlice(p.AllowedHosts),
		string(p.AutonomyMode), p.MaxConcurrentRuns, p.MaxReworkRounds, p.MaxHealAttempts,
		marshalStringSlice(p.ProtectedGlobs), p.TestCommand, p.PreviewCommand, boolToInt(p.PreQAGateEnabled),
		boolToInt(p.GitHubSyncEnabled), p.GitHubSyncLabel, p.GitHubLastSyncedAt,
		p.WebhookURL, p.WebhookSecretEncrypted, marshalStringSlice(p.WebhookEvents),
		p.BudgetLimitUSD, p.DefaultIssueBudgetUSD, p.UpdatedAt, p.ID,
	)
	if err != nil {
		return Project{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Project{}, ErrNotFound
	}
	p.HasGitCredential = p.GitCredentialEncrypted != ""
	p.HasWebhookSecret = p.WebhookSecretEncrypted != ""
	return p, nil
}

func (s *Store) TouchProjectGitHubSynced(ctx context.Context, projectID, syncedAt string) error {
	if syncedAt == "" {
		syncedAt = nowUTC()
	}
	_, err := s.db.ExecContext(ctx, `UPDATE projects SET github_last_synced_at = ?, updated_at = ? WHERE id = ?`, syncedAt, nowUTC(), projectID)
	return err
}

func (s *Store) DeleteProject(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM projects WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Epics ---

func (s *Store) CreateEpic(ctx context.Context, projectKey string, e Epic) (Epic, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Epic{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var nextNum int64
	if err := tx.QueryRowContext(ctx, `SELECT next_epic_number FROM projects WHERE id = ?`, e.ProjectID).Scan(&nextNum); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Epic{}, ErrNotFound
		}
		return Epic{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE projects SET next_epic_number = ? WHERE id = ?`, nextNum+1, e.ProjectID); err != nil {
		return Epic{}, err
	}

	now := nowUTC()
	e.Number = nextNum
	e.Key = fmt.Sprintf("%s-E%d", strings.ToUpper(projectKey), e.Number)
	if e.Color == "" {
		e.Color = "#6554C0"
	}
	if e.Status == "" {
		e.Status = "open"
	}
	if e.IntegrationBranch == "" {
		e.IntegrationBranch = domain.EpicBranchName(projectKey, e.Number, e.Title)
	}
	e.CreatedAt = now
	e.UpdatedAt = now

	_, err = tx.ExecContext(ctx, `
		INSERT INTO epics (
			id, project_id, number, title, description, color, status,
			integration_branch, pr_number, pr_url, pr_state, finalized_at, finalize_error,
			created_by_user_id, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.ID, e.ProjectID, e.Number, e.Title, e.Description, e.Color, e.Status,
		e.IntegrationBranch, e.PRNumber, e.PRURL, e.PRState, e.FinalizedAt, e.FinalizeError,
		nullStr(e.CreatedByUserID), e.CreatedAt, e.UpdatedAt,
	)
	if err != nil {
		return Epic{}, err
	}
	if err := tx.Commit(); err != nil {
		return Epic{}, err
	}
	return e, nil
}

func (s *Store) ListEpics(ctx context.Context, projectID, projectKey string) ([]Epic, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT e.id, e.project_id, e.number, e.title, e.description, e.color, e.status,
		       e.integration_branch, e.pr_number, e.pr_url, e.pr_state, e.finalized_at, e.finalize_error,
		       COALESCE(e.created_by_user_id, ''), e.created_at, e.updated_at,
		       (SELECT COUNT(*) FROM issues i WHERE i.epic_id = e.id AND i.status != 'canceled') AS total_issues,
		       (SELECT COUNT(*) FROM issues i WHERE i.epic_id = e.id AND i.status = 'done') AS done_issues
		FROM epics e
		WHERE e.project_id = ?
		ORDER BY e.number ASC`, projectID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Epic, 0)
	for rows.Next() {
		var e Epic
		if err := rows.Scan(
			&e.ID, &e.ProjectID, &e.Number, &e.Title, &e.Description, &e.Color, &e.Status,
			&e.IntegrationBranch, &e.PRNumber, &e.PRURL, &e.PRState, &e.FinalizedAt, &e.FinalizeError,
			&e.CreatedByUserID, &e.CreatedAt, &e.UpdatedAt, &e.TotalIssues, &e.DoneIssues,
		); err != nil {
			return nil, err
		}
		e.Key = fmt.Sprintf("%s-E%d", strings.ToUpper(projectKey), e.Number)
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) UpdateEpic(ctx context.Context, e Epic) (Epic, error) {
	e.UpdatedAt = nowUTC()
	res, err := s.db.ExecContext(ctx, `
		UPDATE epics SET title = ?, description = ?, color = ?, status = ?, updated_at = ?
		WHERE id = ? AND project_id = ?`,
		e.Title, e.Description, e.Color, e.Status, e.UpdatedAt, e.ID, e.ProjectID,
	)
	if err != nil {
		return Epic{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Epic{}, ErrNotFound
	}
	return e, nil
}

func (s *Store) DeleteEpic(ctx context.Context, projectID, epicID string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM epics WHERE id = ? AND project_id = ?`, epicID, projectID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Provider Credentials ---

func (s *Store) UpsertProviderCredential(ctx context.Context, cred ProviderCredential) (ProviderCredential, error) {
	if cred.UpdatedAt == "" {
		cred.UpdatedAt = nowUTC()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO provider_credentials (env_var, credential_encrypted, updated_by_user_id, updated_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(env_var) DO UPDATE SET
			credential_encrypted = excluded.credential_encrypted,
			updated_by_user_id = excluded.updated_by_user_id,
			updated_at = excluded.updated_at`,
		cred.EnvVar, cred.CredentialEncrypted, nullStr(cred.UpdatedByUserID), cred.UpdatedAt,
	)
	if err != nil {
		return ProviderCredential{}, fmt.Errorf("store: upsert provider credential: %w", err)
	}
	return cred, nil
}

func (s *Store) GetProviderCredential(ctx context.Context, envVar string) (ProviderCredential, error) {
	var c ProviderCredential
	err := s.db.QueryRowContext(ctx, `
		SELECT env_var, credential_encrypted, COALESCE(updated_by_user_id, ''), updated_at
		FROM provider_credentials WHERE env_var = ?`, envVar,
	).Scan(&c.EnvVar, &c.CredentialEncrypted, &c.UpdatedByUserID, &c.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return ProviderCredential{}, ErrNotFound
	}
	return c, err
}

func (s *Store) ListProviderCredentials(ctx context.Context) ([]ProviderCredential, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT env_var, credential_encrypted, COALESCE(updated_by_user_id, ''), updated_at
		FROM provider_credentials ORDER BY env_var ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ProviderCredential, 0)
	for rows.Next() {
		var c ProviderCredential
		if err := rows.Scan(&c.EnvVar, &c.CredentialEncrypted, &c.UpdatedByUserID, &c.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) DeleteProviderCredential(ctx context.Context, envVar string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM provider_credentials WHERE env_var = ?`, envVar)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Audit Events ---

func (s *Store) RecordAuditEvent(ctx context.Context, ev AuditEvent) error {
	if ev.CreatedAt == "" {
		ev.CreatedAt = nowUTC()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO audit_events (id, project_id, actor_type, actor_id, action, host, result, reason, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ev.ID, nullStr(ev.ProjectID), ev.ActorType, ev.ActorID, ev.Action, ev.Host, ev.Result, ev.Reason, ev.CreatedAt,
	)
	return err
}

func (s *Store) ListAuditEvents(ctx context.Context, projectID string, limit int) ([]AuditEvent, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var rows *sql.Rows
	var err error
	if projectID == "" {
		rows, err = s.db.QueryContext(ctx, `
			SELECT id, COALESCE(project_id, ''), actor_type, actor_id, action, host, result, reason, created_at
			FROM audit_events ORDER BY created_at DESC LIMIT ?`, limit)
	} else {
		rows, err = s.db.QueryContext(ctx, `
			SELECT id, COALESCE(project_id, ''), actor_type, actor_id, action, host, result, reason, created_at
			FROM audit_events WHERE project_id = ? ORDER BY created_at DESC LIMIT ?`, projectID, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AuditEvent, 0)
	for rows.Next() {
		var ev AuditEvent
		if err := rows.Scan(&ev.ID, &ev.ProjectID, &ev.ActorType, &ev.ActorID, &ev.Action, &ev.Host, &ev.Result, &ev.Reason, &ev.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}
