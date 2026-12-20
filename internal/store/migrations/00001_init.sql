-- Cadence v1 initial schema (SQLite WAL, Postgres-portable DDL)

CREATE TABLE IF NOT EXISTS users (
    id TEXT PRIMARY KEY,
    username TEXT NOT NULL UNIQUE,
    display_name TEXT NOT NULL,
    email TEXT NOT NULL DEFAULT '',
    avatar_initials TEXT NOT NULL DEFAULT 'U',
    password_hash TEXT NOT NULL DEFAULT '',
    role TEXT NOT NULL DEFAULT 'admin' CHECK (role IN ('admin', 'member')),
    created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS sessions (
    token_hash TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at TEXT NOT NULL,
    created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_sessions_user ON sessions(user_id);
CREATE INDEX IF NOT EXISTS idx_sessions_expires ON sessions(expires_at);

CREATE TABLE IF NOT EXISTS projects (
    id TEXT PRIMARY KEY,
    key TEXT NOT NULL UNIQUE,
    slug TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    root_dir TEXT NOT NULL DEFAULT '',
    default_branch TEXT NOT NULL DEFAULT 'main',
    stack_json TEXT NOT NULL DEFAULT '[]',
    api_token_hash TEXT NOT NULL DEFAULT '',
    repo_url TEXT NOT NULL DEFAULT '',
    git_username TEXT NOT NULL DEFAULT '',
    git_credential_encrypted TEXT NOT NULL DEFAULT '',
    allowed_hosts_json TEXT NOT NULL DEFAULT '[]',
    autonomy_mode TEXT NOT NULL DEFAULT 'risk_gated' CHECK (autonomy_mode IN ('manual', 'risk_gated', 'full_auto')),
    max_concurrent_runs INTEGER NOT NULL DEFAULT 2,
    max_rework_rounds INTEGER NOT NULL DEFAULT 3,
    max_heal_attempts INTEGER NOT NULL DEFAULT 2,
    protected_globs_json TEXT NOT NULL DEFAULT '[]',
    test_command TEXT NOT NULL DEFAULT '',
    preview_command TEXT NOT NULL DEFAULT '',
    budget_limit_usd REAL NOT NULL DEFAULT 50.0,
    default_issue_budget_usd REAL NOT NULL DEFAULT 5.0,
    next_issue_number INTEGER NOT NULL DEFAULT 1,
    next_epic_number INTEGER NOT NULL DEFAULT 1,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS epics (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    number INTEGER NOT NULL,
    title TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    color TEXT NOT NULL DEFAULT '#6554C0',
    status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'integrating', 'pr_open', 'merged', 'canceled')),
    integration_branch TEXT NOT NULL DEFAULT '',
    pr_number INTEGER NOT NULL DEFAULT 0,
    pr_url TEXT NOT NULL DEFAULT '',
    pr_state TEXT NOT NULL DEFAULT '',
    finalized_at TEXT NOT NULL DEFAULT '',
    finalize_error TEXT NOT NULL DEFAULT '',
    created_by_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE(project_id, number)
);
CREATE INDEX IF NOT EXISTS idx_epics_project ON epics(project_id);

CREATE TABLE IF NOT EXISTS agents (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    handle TEXT NOT NULL,
    provider TEXT NOT NULL DEFAULT 'claude',
    model TEXT NOT NULL DEFAULT '',
    cli_command TEXT NOT NULL DEFAULT 'claude',
    role TEXT NOT NULL DEFAULT 'developer' CHECK (role IN ('lead', 'developer', 'reviewer')),
    discipline TEXT NOT NULL DEFAULT 'general',
    effort_tier TEXT NOT NULL DEFAULT 'medium',
    avatar_color TEXT NOT NULL DEFAULT '#0052CC',
    system_prompt TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'idle' CHECK (status IN ('idle', 'working', 'blocked', 'paused')),
    enabled INTEGER NOT NULL DEFAULT 1,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE(project_id, handle)
);
CREATE INDEX IF NOT EXISTS idx_agents_project ON agents(project_id);

CREATE TABLE IF NOT EXISTS issues (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    epic_id TEXT REFERENCES epics(id) ON DELETE SET NULL,
    parent_issue_id TEXT REFERENCES issues(id) ON DELETE SET NULL,
    number INTEGER NOT NULL,
    issue_type TEXT NOT NULL DEFAULT 'story' CHECK (issue_type IN ('story', 'task', 'bug', 'spike', 'subtask')),
    title TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    acceptance_criteria_json TEXT NOT NULL DEFAULT '[]',
    rank REAL NOT NULL DEFAULT 1000.0,
    discipline TEXT NOT NULL DEFAULT 'general',
    story_points INTEGER NOT NULL DEFAULT 0,
    priority TEXT NOT NULL DEFAULT 'medium' CHECK (priority IN ('highest', 'high', 'medium', 'low', 'lowest')),
    labels_json TEXT NOT NULL DEFAULT '[]',
    status TEXT NOT NULL DEFAULT 'backlog' CHECK (status IN ('backlog', 'todo', 'in_progress', 'in_review', 'approved', 'merging', 'done', 'escalated', 'canceled')),
    merge_state TEXT NOT NULL DEFAULT 'none' CHECK (merge_state IN ('none', 'queued', 'merging', 'merged', 'failed')),
    merged_sha TEXT NOT NULL DEFAULT '',
    ready INTEGER NOT NULL DEFAULT 0,
    assigned_agent_id TEXT REFERENCES agents(id) ON DELETE SET NULL,
    recommended_agent_id TEXT REFERENCES agents(id) ON DELETE SET NULL,
    assigned_by TEXT NOT NULL DEFAULT '' CHECK (assigned_by IN ('', 'user', 'lead', 'auto')),
    reporter_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    branch_name TEXT NOT NULL DEFAULT '',
    worktree_path TEXT NOT NULL DEFAULT '',
    shape_key TEXT NOT NULL DEFAULT '',
    review_rounds INTEGER NOT NULL DEFAULT 0,
    heal_attempts INTEGER NOT NULL DEFAULT 0,
    needs_human INTEGER NOT NULL DEFAULT 0,
    human_reason TEXT NOT NULL DEFAULT '',
    budget_usd REAL NOT NULL DEFAULT 5.0,
    cost_usd REAL NOT NULL DEFAULT 0.0,
    tokens_in INTEGER NOT NULL DEFAULT 0,
    tokens_out INTEGER NOT NULL DEFAULT 0,
    created_by_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    completed_at TEXT NOT NULL DEFAULT '',
    UNIQUE(project_id, number)
);
CREATE INDEX IF NOT EXISTS idx_issues_project_status ON issues(project_id, status, rank);
CREATE INDEX IF NOT EXISTS idx_issues_epic ON issues(epic_id);
CREATE INDEX IF NOT EXISTS idx_issues_assigned_agent ON issues(assigned_agent_id);
CREATE INDEX IF NOT EXISTS idx_issues_needs_human ON issues(project_id, needs_human);

CREATE TABLE IF NOT EXISTS issue_dependencies (
    issue_id TEXT NOT NULL REFERENCES issues(id) ON DELETE CASCADE,
    depends_on_issue_id TEXT NOT NULL REFERENCES issues(id) ON DELETE CASCADE,
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    link_type TEXT NOT NULL DEFAULT 'blocks' CHECK (link_type IN ('blocks', 'relates_to')),
    created_at TEXT NOT NULL,
    PRIMARY KEY (issue_id, depends_on_issue_id)
);
CREATE INDEX IF NOT EXISTS idx_deps_project ON issue_dependencies(project_id);
CREATE INDEX IF NOT EXISTS idx_deps_target ON issue_dependencies(depends_on_issue_id);

CREATE TABLE IF NOT EXISTS issue_comments (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    issue_id TEXT NOT NULL REFERENCES issues(id) ON DELETE CASCADE,
    author_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    author_agent_id TEXT REFERENCES agents(id) ON DELETE SET NULL,
    kind TEXT NOT NULL DEFAULT 'comment' CHECK (kind IN ('comment', 'directive', 'handoff', 'qa_verdict', 'system', 'escalation')),
    body TEXT NOT NULL,
    mentions_json TEXT NOT NULL DEFAULT '[]',
    file_path TEXT NOT NULL DEFAULT '',
    line_number INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_comments_issue ON issue_comments(issue_id, created_at);

CREATE TABLE IF NOT EXISTS issue_history (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    issue_id TEXT NOT NULL REFERENCES issues(id) ON DELETE CASCADE,
    actor_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    actor_agent_id TEXT REFERENCES agents(id) ON DELETE SET NULL,
    field TEXT NOT NULL,
    old_value TEXT NOT NULL DEFAULT '',
    new_value TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_history_issue ON issue_history(issue_id, created_at);

CREATE TABLE IF NOT EXISTS agent_runs (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    issue_id TEXT NOT NULL REFERENCES issues(id) ON DELETE CASCADE,
    agent_id TEXT REFERENCES agents(id) ON DELETE SET NULL,
    kind TEXT NOT NULL DEFAULT 'implement' CHECK (kind IN ('plan', 'implement', 'review', 'heal', 'directive')),
    status TEXT NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'running', 'succeeded', 'failed', 'canceled', 'timed_out')),
    provider TEXT NOT NULL DEFAULT '',
    model TEXT NOT NULL DEFAULT '',
    cli_session_id TEXT NOT NULL DEFAULT '',
    worktree_path TEXT NOT NULL DEFAULT '',
    prompt_summary TEXT NOT NULL DEFAULT '',
    exit_code INTEGER NOT NULL DEFAULT 0,
    error_summary TEXT NOT NULL DEFAULT '',
    tokens_in INTEGER NOT NULL DEFAULT 0,
    tokens_out INTEGER NOT NULL DEFAULT 0,
    cache_read_tokens INTEGER NOT NULL DEFAULT 0,
    cost_usd REAL NOT NULL DEFAULT 0.0,
    started_at TEXT NOT NULL,
    heartbeat_at TEXT NOT NULL,
    finished_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_runs_issue ON agent_runs(issue_id, started_at);
CREATE INDEX IF NOT EXISTS idx_runs_project_status ON agent_runs(project_id, status);

CREATE TABLE IF NOT EXISTS run_events (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id TEXT NOT NULL REFERENCES agent_runs(id) ON DELETE CASCADE,
    seq INTEGER NOT NULL,
    kind TEXT NOT NULL,
    payload_json TEXT NOT NULL DEFAULT '{}',
    created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_run_events_run ON run_events(run_id, seq);

CREATE TABLE IF NOT EXISTS story_outcomes (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    issue_id TEXT NOT NULL REFERENCES issues(id) ON DELETE CASCADE,
    agent_provider TEXT NOT NULL DEFAULT '',
    agent_model TEXT NOT NULL DEFAULT '',
    discipline TEXT NOT NULL DEFAULT 'general',
    story_points INTEGER NOT NULL DEFAULT 0,
    shape_key TEXT NOT NULL DEFAULT '',
    terminal_status TEXT NOT NULL CHECK (terminal_status IN ('done', 'escalated', 'canceled')),
    first_pass_clean INTEGER NOT NULL DEFAULT 0,
    review_rounds INTEGER NOT NULL DEFAULT 0,
    heal_attempts INTEGER NOT NULL DEFAULT 0,
    tokens_total INTEGER NOT NULL DEFAULT 0,
    cost_usd REAL NOT NULL DEFAULT 0.0,
    duration_sec INTEGER NOT NULL DEFAULT 0,
    recorded_at TEXT NOT NULL,
    UNIQUE(issue_id, terminal_status)
);
CREATE INDEX IF NOT EXISTS idx_outcomes_project ON story_outcomes(project_id, recorded_at);

CREATE TABLE IF NOT EXISTS memories (
    id TEXT PRIMARY KEY,
    project_id TEXT REFERENCES projects(id) ON DELETE CASCADE,
    scope TEXT NOT NULL DEFAULT 'project' CHECK (scope IN ('project', 'global')),
    source_issue_id TEXT REFERENCES issues(id) ON DELETE SET NULL,
    source_kind TEXT NOT NULL DEFAULT 'manual' CHECK (source_kind IN ('qa_rejection', 'merge_heal', 'manual')),
    category TEXT NOT NULL DEFAULT 'general',
    file_pattern TEXT NOT NULL DEFAULT '',
    error_evidence TEXT NOT NULL DEFAULT '',
    lesson TEXT NOT NULL,
    effective INTEGER NOT NULL DEFAULT 1,
    superseded_by_id TEXT REFERENCES memories(id) ON DELETE SET NULL,
    created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_memories_scope ON memories(scope, project_id, effective);

CREATE TABLE IF NOT EXISTS preview_annotations (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    issue_id TEXT NOT NULL REFERENCES issues(id) ON DELETE CASCADE,
    author_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    viewport TEXT NOT NULL DEFAULT 'desktop' CHECK (viewport IN ('desktop', 'tablet', 'mobile')),
    x_pct REAL NOT NULL DEFAULT 0,
    y_pct REAL NOT NULL DEFAULT 0,
    url_path TEXT NOT NULL DEFAULT '/',
    selector TEXT NOT NULL DEFAULT '',
    note TEXT NOT NULL,
    resolved INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_annotations_issue ON preview_annotations(issue_id);

-- Nullable project_id with ON DELETE SET NULL fixes Shepherd v1's bug where
-- unknown-token/lockout/revoke-all denials (uuid.Nil) were dropped by FK constraints.
CREATE TABLE IF NOT EXISTS audit_events (
    id TEXT PRIMARY KEY,
    project_id TEXT REFERENCES projects(id) ON DELETE SET NULL,
    actor_type TEXT NOT NULL,
    actor_id TEXT NOT NULL DEFAULT '',
    action TEXT NOT NULL,
    host TEXT NOT NULL DEFAULT '',
    result TEXT NOT NULL CHECK (result IN ('allowed', 'denied', 'error')),
    reason TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_audit_project_time ON audit_events(project_id, created_at);
