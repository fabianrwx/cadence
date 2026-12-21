-- Per-project outbound webhooks (Slack, Discord, or HMAC-signed JSON).

ALTER TABLE projects ADD COLUMN webhook_url TEXT NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN webhook_secret_encrypted TEXT NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN webhook_events_json TEXT NOT NULL DEFAULT '["needs_human","merge_failed","epic_pr_opened","budget_alert"]';
