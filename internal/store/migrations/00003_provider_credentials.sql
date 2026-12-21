-- Optional AES-256-GCM encrypted LLM provider API keys (allowlisted env var names only).

CREATE TABLE IF NOT EXISTS provider_credentials (
    env_var TEXT PRIMARY KEY,
    credential_encrypted TEXT NOT NULL,
    updated_by_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    updated_at TEXT NOT NULL
);
