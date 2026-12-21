-- Bidirectional GitHub Issue import and PR review feedback tracking.

ALTER TABLE projects ADD COLUMN github_sync_enabled INTEGER NOT NULL DEFAULT 0;
ALTER TABLE projects ADD COLUMN github_sync_label TEXT NOT NULL DEFAULT 'cadence';
ALTER TABLE projects ADD COLUMN github_last_synced_at TEXT NOT NULL DEFAULT '';

ALTER TABLE issues ADD COLUMN github_issue_number INTEGER NOT NULL DEFAULT 0;
ALTER TABLE issues ADD COLUMN github_issue_url TEXT NOT NULL DEFAULT '';

CREATE UNIQUE INDEX IF NOT EXISTS idx_issues_github_unique
    ON issues(project_id, github_issue_number)
    WHERE github_issue_number > 0;

CREATE TABLE IF NOT EXISTS github_synced_feedback (
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    external_id TEXT NOT NULL,
    kind TEXT NOT NULL,
    issue_id TEXT REFERENCES issues(id) ON DELETE CASCADE,
    created_at TEXT NOT NULL,
    PRIMARY KEY (project_id, external_id)
);
