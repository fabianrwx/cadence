-- Per-project toggle for the deterministic Pre-QA build/test verification gate.

ALTER TABLE projects ADD COLUMN pre_qa_gate_enabled INTEGER NOT NULL DEFAULT 1;
