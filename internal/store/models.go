package store

import (
	"encoding/json"
	"errors"

	"github.com/fabianrwx/cadence/internal/domain"
)

var (
	ErrNotFound = errors.New("store: not found")
	ErrConflict = errors.New("store: conflict or concurrent state change")
)

type User struct {
	ID             string `json:"id"`
	Username       string `json:"username"`
	DisplayName    string `json:"display_name"`
	Email          string `json:"email"`
	AvatarInitials string `json:"avatar_initials"`
	PasswordHash   string `json:"-"`
	Role           string `json:"role"`
	CreatedAt      string `json:"created_at"`
}

type Session struct {
	TokenHash string `json:"-"`
	UserID    string `json:"user_id"`
	ExpiresAt string `json:"expires_at"`
	CreatedAt string `json:"created_at"`
}

type UserInvite struct {
	ID              string `json:"id"`
	TokenHash       string `json:"-"`
	Email           string `json:"email"`
	Role            string `json:"role"`
	CreatedByUserID string `json:"created_by_user_id"`
	ExpiresAt       string `json:"expires_at"`
	UsedAt          string `json:"used_at"`
	UsedByUserID    string `json:"used_by_user_id"`
	CreatedAt       string `json:"created_at"`
}

type ProviderCredential struct {
	EnvVar              string `json:"env_var"`
	CredentialEncrypted string `json:"-"`
	UpdatedByUserID     string `json:"updated_by_user_id"`
	UpdatedAt           string `json:"updated_at"`
}

type Project struct {
	ID                     string              `json:"id"`
	Key                    string              `json:"key"`
	Slug                   string              `json:"slug"`
	Name                   string              `json:"name"`
	Description            string              `json:"description"`
	RootDir                string              `json:"root_dir"`
	DefaultBranch          string              `json:"default_branch"`
	Stack                  []string            `json:"stack"`
	APITokenHash           string              `json:"-"`
	RepoURL                string              `json:"repo_url"`
	GitUsername            string              `json:"git_username"`
	GitCredentialEncrypted string              `json:"-"`
	HasGitCredential       bool                `json:"has_git_credential"`
	AllowedHosts           []string            `json:"allowed_hosts"`
	AutonomyMode           domain.AutonomyMode `json:"autonomy_mode"`
	MaxConcurrentRuns      int                 `json:"max_concurrent_runs"`
	MaxReworkRounds        int                 `json:"max_rework_rounds"`
	MaxHealAttempts        int                 `json:"max_heal_attempts"`
	ProtectedGlobs         []string            `json:"protected_globs"`
	TestCommand            string              `json:"test_command"`
	PreviewCommand         string              `json:"preview_command"`
	PreQAGateEnabled       bool                `json:"pre_qa_gate_enabled"`
	GitHubSyncEnabled      bool                `json:"github_sync_enabled"`
	GitHubSyncLabel        string              `json:"github_sync_label"`
	GitHubLastSyncedAt     string              `json:"github_last_synced_at"`
	WebhookURL             string              `json:"webhook_url"`
	WebhookSecretEncrypted string              `json:"-"`
	HasWebhookSecret       bool                `json:"has_webhook_secret"`
	WebhookEvents          []string            `json:"webhook_events"`
	BudgetLimitUSD         float64             `json:"budget_limit_usd"`
	DefaultIssueBudgetUSD  float64             `json:"default_issue_budget_usd"`
	NextIssueNumber        int64               `json:"next_issue_number"`
	NextEpicNumber         int64               `json:"next_epic_number"`
	CreatedAt              string              `json:"created_at"`
	UpdatedAt              string              `json:"updated_at"`
}

type Epic struct {
	ID                string `json:"id"`
	ProjectID         string `json:"project_id"`
	Number            int64  `json:"number"`
	Key               string `json:"key"`
	Title             string `json:"title"`
	Description       string `json:"description"`
	Color             string `json:"color"`
	Status            string `json:"status"`
	IntegrationBranch string `json:"integration_branch"`
	PRNumber          int    `json:"pr_number"`
	PRURL             string `json:"pr_url"`
	PRState           string `json:"pr_state"`
	FinalizedAt       string `json:"finalized_at"`
	FinalizeError     string `json:"finalize_error"`
	CreatedByUserID   string `json:"created_by_user_id,omitempty"`
	CreatedAt         string `json:"created_at"`
	UpdatedAt         string `json:"updated_at"`
	// Computed summary fields populated on list/get
	TotalIssues int `json:"total_issues"`
	DoneIssues  int `json:"done_issues"`
}

type Agent struct {
	ID           string            `json:"id"`
	ProjectID    string            `json:"project_id"`
	Name         string            `json:"name"`
	Handle       string            `json:"handle"`
	Provider     string            `json:"provider"`
	Model        string            `json:"model"`
	CLICommand   string            `json:"cli_command"`
	Role         domain.AgentRole  `json:"role"`
	Discipline   domain.Discipline `json:"discipline"`
	EffortTier   string            `json:"effort_tier"`
	AvatarColor  string            `json:"avatar_color"`
	SystemPrompt string            `json:"system_prompt"`
	Status       string            `json:"status"`
	Enabled      bool              `json:"enabled"`
	CreatedAt    string            `json:"created_at"`
	UpdatedAt    string            `json:"updated_at"`
}

type AcceptanceCriterion struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	Done bool   `json:"done"`
}

type Issue struct {
	ID                 string                `json:"id"`
	ProjectID          string                `json:"project_id"`
	ProjectKey         string                `json:"project_key"`
	Key                string                `json:"key"`
	EpicID             string                `json:"epic_id,omitempty"`
	ParentIssueID      string                `json:"parent_issue_id,omitempty"`
	Number             int64                 `json:"number"`
	IssueType          domain.IssueType      `json:"issue_type"`
	Title              string                `json:"title"`
	Description        string                `json:"description"`
	AcceptanceCriteria []AcceptanceCriterion `json:"acceptance_criteria"`
	Rank               float64               `json:"rank"`
	Discipline         domain.Discipline     `json:"discipline"`
	StoryPoints        int                   `json:"story_points"`
	Priority           domain.Priority       `json:"priority"`
	Labels             []string              `json:"labels"`
	Status             domain.IssueStatus    `json:"status"`
	MergeState         domain.MergeState     `json:"merge_state"`
	MergedSHA          string                `json:"merged_sha"`
	Ready              bool                  `json:"ready"`
	AssignedAgentID    string                `json:"assigned_agent_id,omitempty"`
	RecommendedAgentID string                `json:"recommended_agent_id,omitempty"`
	AssignedBy         string                `json:"assigned_by"`
	ReporterUserID     string                `json:"reporter_user_id,omitempty"`
	BranchName         string                `json:"branch_name"`
	WorktreePath       string                `json:"worktree_path"`
	ShapeKey           string                `json:"shape_key"`
	ReviewRounds       int                   `json:"review_rounds"`
	HealAttempts       int                   `json:"heal_attempts"`
	NeedsHuman         bool                  `json:"needs_human"`
	HumanReason        string                `json:"human_reason"`
	BudgetUSD          float64               `json:"budget_usd"`
	CostUSD            float64               `json:"cost_usd"`
	TokensIn           int64                 `json:"tokens_in"`
	TokensOut          int64                 `json:"tokens_out"`
	GitHubIssueNumber  int                   `json:"github_issue_number,omitempty"`
	GitHubIssueURL     string                `json:"github_issue_url,omitempty"`
	CreatedByUserID    string                `json:"created_by_user_id,omitempty"`
	CreatedAt          string                `json:"created_at"`
	UpdatedAt          string                `json:"updated_at"`
	CompletedAt        string                `json:"completed_at,omitempty"`
}

type IssueDependency struct {
	IssueID          string `json:"issue_id"`
	DependsOnIssueID string `json:"depends_on_issue_id"`
	ProjectID        string `json:"project_id"`
	LinkType         string `json:"link_type"`
	CreatedAt        string `json:"created_at"`
}

type IssueComment struct {
	ID            string             `json:"id"`
	ProjectID     string             `json:"project_id"`
	IssueID       string             `json:"issue_id"`
	AuthorUserID  string             `json:"author_user_id,omitempty"`
	AuthorAgentID string             `json:"author_agent_id,omitempty"`
	AuthorName    string             `json:"author_name"`
	AuthorKind    string             `json:"author_kind"` // "user" | "agent" | "system"
	AuthorColor   string             `json:"author_color,omitempty"`
	Kind          domain.CommentKind `json:"kind"`
	Body          string             `json:"body"`
	Mentions      []string           `json:"mentions"`
	FilePath      string             `json:"file_path,omitempty"`
	LineNumber    int                `json:"line_number,omitempty"`
	CreatedAt     string             `json:"created_at"`
	UpdatedAt     string             `json:"updated_at"`
}

type IssueHistory struct {
	ID           string `json:"id"`
	ProjectID    string `json:"project_id"`
	IssueID      string `json:"issue_id"`
	ActorUserID  string `json:"actor_user_id,omitempty"`
	ActorAgentID string `json:"actor_agent_id,omitempty"`
	ActorName    string `json:"actor_name"`
	Field        string `json:"field"`
	OldValue     string `json:"old_value"`
	NewValue     string `json:"new_value"`
	CreatedAt    string `json:"created_at"`
}

type AgentRun struct {
	ID              string  `json:"id"`
	ProjectID       string  `json:"project_id"`
	IssueID         string  `json:"issue_id"`
	AgentID         string  `json:"agent_id,omitempty"`
	AgentName       string  `json:"agent_name,omitempty"`
	Kind            string  `json:"kind"`
	Status          string  `json:"status"`
	Provider        string  `json:"provider"`
	Model           string  `json:"model"`
	CLISessionID    string  `json:"cli_session_id,omitempty"`
	WorktreePath    string  `json:"worktree_path,omitempty"`
	PromptSummary   string  `json:"prompt_summary"`
	ExitCode        int     `json:"exit_code"`
	ErrorSummary    string  `json:"error_summary,omitempty"`
	TokensIn        int64   `json:"tokens_in"`
	TokensOut       int64   `json:"tokens_out"`
	CacheReadTokens int64   `json:"cache_read_tokens"`
	CostUSD         float64 `json:"cost_usd"`
	StartedAt       string  `json:"started_at"`
	HeartbeatAt     string  `json:"heartbeat_at"`
	FinishedAt      string  `json:"finished_at,omitempty"`
}

type RunEvent struct {
	ID          int64           `json:"id"`
	RunID       string          `json:"run_id"`
	Seq         int             `json:"seq"`
	Kind        string          `json:"kind"`
	PayloadJSON json.RawMessage `json:"payload"`
	CreatedAt   string          `json:"created_at"`
}

// MissionRun enriches AgentRun with issue and agent display metadata plus
// recent structured stream events for the Live Mission Control view.
type MissionRun struct {
	AgentRun
	IssueKey         string     `json:"issue_key"`
	IssueTitle       string     `json:"issue_title"`
	IssueStatus      string     `json:"issue_status"`
	AgentHandle      string     `json:"agent_handle"`
	AgentAvatarColor string     `json:"agent_avatar_color"`
	AgentRole        string     `json:"agent_role"`
	Events           []RunEvent `json:"events,omitempty"`
}

type AuditEvent struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id,omitempty"`
	ActorType string `json:"actor_type"`
	ActorID   string `json:"actor_id"`
	Action    string `json:"action"`
	Host      string `json:"host"`
	Result    string `json:"result"`
	Reason    string `json:"reason"`
	CreatedAt string `json:"created_at"`
}

func marshalStringSlice(items []string) string {
	if items == nil {
		items = []string{}
	}
	b, _ := json.Marshal(items)
	return string(b)
}

func unmarshalStringSlice(raw string) []string {
	var out []string
	if raw == "" {
		return []string{}
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil || out == nil {
		return []string{}
	}
	return out
}

func marshalAC(items []AcceptanceCriterion) string {
	if items == nil {
		items = []AcceptanceCriterion{}
	}
	b, _ := json.Marshal(items)
	return string(b)
}

func unmarshalAC(raw string) []AcceptanceCriterion {
	var out []AcceptanceCriterion
	if raw == "" {
		return []AcceptanceCriterion{}
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil || out == nil {
		return []AcceptanceCriterion{}
	}
	return out
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
