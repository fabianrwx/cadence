-- Persistent project-level Lead Architect planning chat thread.
CREATE TABLE IF NOT EXISTS architect_messages (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    role TEXT NOT NULL CHECK (role IN ('user', 'assistant', 'system')),
    author_name TEXT NOT NULL DEFAULT '',
    content TEXT NOT NULL,
    provider TEXT NOT NULL DEFAULT '',
    model TEXT NOT NULL DEFAULT '',
    cli_session_id TEXT NOT NULL DEFAULT '',
    tokens_in INTEGER NOT NULL DEFAULT 0,
    tokens_out INTEGER NOT NULL DEFAULT 0,
    cache_read_tokens INTEGER NOT NULL DEFAULT 0,
    cost_usd REAL NOT NULL DEFAULT 0.0,
    tool_calls_json TEXT NOT NULL DEFAULT '[]',
    status TEXT NOT NULL DEFAULT 'done' CHECK (status IN ('running', 'done', 'failed', 'canceled')),
    created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_architect_messages_project ON architect_messages(project_id, created_at);
