# Cadence

**Enterprise Jira-style Agentic Software Factory** — a single static Go binary with an embedded React + TypeScript + Tailwind UI where autonomous CLI coding agents (**Claude Code**, **Agy / Gemini**, **Codex**, or custom CLIs) execute the complete engineering lifecycle inside isolated Git worktrees.

---

## Product Tour

> Captured live from an autonomous multi-provider **Claude Code + Agy** delivery of *FlagForge* (backend Go API → auto-unblocked frontend console → QA `CHANGES_REQUESTED` rejection → automatic Living Memory capture → developer `--resume` retry → QA `PASS` → Merge Queue integration).

### Active Board — Light & Dark Mode
| Light Mode | Dark Mode |
|---|---|
| ![Cadence Active Board in Light Mode](docs/screenshots/board-light.png) | ![Cadence Active Board in Dark Mode](docs/screenshots/board-dark.png) |

### Issue Detail, Subtasks & Live Embedded Preview
| Issue Detail (Subtasks, Acceptance Criteria, Spend & QA Rounds) | Live Preview Server inside Issue Detail (`FLAG-2`) |
|---|---|
| ![Cadence Issue Detail with Subtasks and QA Rounds](docs/screenshots/issue-detail-qa-retry.png) | ![Cadence Embedded Live Preview](docs/screenshots/live-preview.png) |

### Epics & Topological Dependency Graph
![Cadence Epics and Topological Dependency DAG](docs/screenshots/epics-dag.png)

### Fleet Intelligence & Living Engineering Memory Fabric
![Cadence Fleet Intelligence and Living Memory Fabric](docs/screenshots/insights-memory.png)

### All Issues Table (Dark Mode)
![Cadence All Issues Table in Dark Mode](docs/screenshots/all-issues-dark.png)

---

## Key Capabilities

- **Enterprise Jira Ergonomics (Light & Dark Mode):** Drag-and-drop Kanban Board with interactive Epic/Agent swimlanes, Backlog with Epics drawer, All Issues filterable/sortable table with bulk actions, full Issue Detail view (inline Markdown spec, checkable Acceptance Criteria, Subtasks, Linked Issues, History audit trail), `Cmd+K` Command Palette, and live SSE push (zero polling loops).
- **Human-Equivalent `@Agent` Directing:** Tag `@marcus-backend` or `@elena-frontend` inside any issue comment or inline diff line to immediately wake/resume (`--resume`) that agent inside the issue's Git worktree.
- **Closed-Loop Autonomous SDLC:**
  - **Lead Architect Decomposition:** One-click **Break Down** dispatches `@aria-lead` (briefed with historical story-shape friction) to create vertical, dependency-linked stories.
  - **Native Headless Runners (Zero Herdr):** Direct subprocess execution with `cmd.Dir = worktree`, `Setpgid` process-group kill, scrubbed env, live structured `run_events`, exact token & USD spend rollup, and real budget circuit breakers.
  - **Approval ≠ Completion:** Independent QA Reviewers verify diffs & tests (`cadence_submit_qa_verdict`); `PASS` enqueues a durable merge rather than marking unmerged code done.
  - **Dedicated `.worktrees/_integration` Merge Queue:** Per-project async workers run pre/post-merge tests, atomically advance target refs via `git update-ref`, record verified `merged_sha`, auto-heal failures, and consolidate completed Epics into **one GitHub PR** with live merge-state sync.
  - **Inline Diff Review & Live Previews:** Per-file structured Diff Viewer with line-level comments + race-free ephemeral Preview Server (`$PORT` injected) with viewport toggles and persisted visual review pins.
- **Fleet Intelligence & Living Memory:** Measures **first-pass clean rate**, cost per clean story, story-shape friction digests, learned agent ranking, and recurrence-pruned project/global lessons.
- **Hardened Security by Default:** Local-first (`--auth local`) or multi-user team (`--auth team` Argon2id + HttpOnly/SameSite/Secure sessions + per-IP login rate limit + same-origin check + strict CSP), versioned AES-256-GCM at-rest encryption (`rotate-key`, `self-test`), fail-closed HTTPS host allowlist, capability-scoped Git credential broker (`cadence git-credential`), online `VACUUM INTO` backups, and a 1:1 `TestAdversarial_*` threat-model suite (`SECURITY_THREAT_MODEL.md`).

---

## Quick Start

### 1. Build from Source
Requires Go `1.27+` and Node `22+` (only for building the embedded UI; the resulting binary has zero runtime dependencies).

```bash
cd web && npm ci && npm run build && cd ..
CGO_ENABLED=0 go build -o bin/cadence ./cmd/cadence
```

### 2. Local-First Solo Mode (Default)
```bash
# Start with a pre-seeded sample Enterprise project:
./bin/cadence serve --addr 127.0.0.1:8080 --seed

# Or start clean:
./bin/cadence serve --addr 127.0.0.1:8080
```
Open **http://127.0.0.1:8080**.

### 3. Multi-User Team Mode
```bash
./bin/cadence init-user --username admin --name "Engineering Lead" --password "your-strong-password"
./bin/cadence serve --addr 0.0.0.0:8080 --auth team --cookie-secure
```

### 4. Operational CLI Commands
```bash
# Consistent online SQLite backup (mode 0600, excludes credential.key):
./bin/cadence backup --out /path/to/cadence-backup.db

# Verify credential encryption key against every stored project secret:
./bin/cadence self-test

# Atomic key rotation (takes mandatory pre-rotation VACUUM INTO backup):
./bin/cadence rotate-key --dry-run
./bin/cadence rotate-key

# Daemon-proxied MCP stdio bridge (never opens a second SQLite connection):
./bin/cadence mcp --url http://127.0.0.1:8080/mcp --token <project-mcp-token>
```

---

## Development & Quality Gate

```bash
# Frontend dev server with HMR (proxies /api -> :8080)
cd web && npm run dev

# Full quality check (CI parity)
go vet ./...
go test ./... -race -count=1
```

See [AGENTS.md](AGENTS.md) for the **Analyze → Build → Harden → Test** engineering standard and [SECURITY_THREAT_MODEL.md](SECURITY_THREAT_MODEL.md) for security invariants.
