# Cadence

**Enterprise Jira-style Agentic Software Factory** — a single static Go binary with an embedded React + TypeScript + Tailwind UI where autonomous CLI coding agents (**Claude Code**, **Gemini CLI**, **OpenAI Codex**, **Pi**, **Antigravity `agy`**, or custom CLIs) execute the complete engineering lifecycle inside isolated Git worktrees.

---

## Documentation Manual

| Guide | What It Covers |
|---|---|
| **[Getting Started & Initial Setup](docs/getting-started.md)** | Local solo install, Docker/container deployment, 2-step First-Run Onboarding (one-time startup token + Agent Runtimes), single-use team invite links, and cloning/syncing remote Git repos. |
| **[Agents, Runtimes & MCP Manual](docs/agents-and-runtimes.md)** | Persistent `/data/tools` CLI installer, container env vars vs. encrypted API key vault, least-privilege key scoping, starter fleet presets, `@agent` directing, and all 12 MCP SDLC tools. |
| **[Operations & Configuration Reference](docs/operations-and-configuration.md)** | Full environment variable reference, CLI subcommands, `/data` directory layout, autonomy modes, `.worktrees/_integration` merge queue, live previews, backups, and atomic key rotation. |
| **[Security Threat Model](SECURITY_THREAT_MODEL.md)** | Threat invariants (T1–T11) mapped 1:1 to executable `-race` regression tests. |
| **[Engineering Operating Manual](AGENTS.md)** | Architecture invariants and the mandatory Analyze → Build → Harden → Test quality gate. |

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
- **Zero-Friction Onboarding & Repository Cloning:**
  - **2-Step First-Run Setup (`--auth team`):** Prints a 256-bit one-time admin setup token to container/terminal logs (eliminating open-setup race conditions), then walks admins through installing coding CLIs into persistent `<data-dir>/tools` and configuring provider API keys (via container env vars or AES-256-GCM encrypted vault).
  - **Single-Use Team Invite Links:** Admins generate expiring `/invite/<token>` links from the **Team** modal so teammates register their own credentials without plaintext passwords in env vars.
  - **Local or Remote Git Cloning + Sync:** Create projects from an existing local checkout or clone directly from an HTTPS Git URL into managed `<data-dir>/repos/<key>` (with optional encrypted PAT, fail-closed host allowlisting, auto-detected default branch, and one-click **Sync from Remote**).
- **Human-Equivalent `@Agent` Directing:** Tag `@marcus-backend` or `@elena-frontend` inside any issue comment or inline diff line to immediately wake/resume (`--resume`) that agent inside the issue's Git worktree.
- **Closed-Loop Autonomous SDLC:**
  - **Live Mission Control ("Factory Floor"):** Side-by-side live agent stream consoles (`thought`, `tool_call`, `command`, `usage`), event filter pills, live token/USD tickers, mid-run `@agent` steering, 1-click Cancel, and expandable run transcripts.
  - **Lead Architect Decomposition & One-Click Spec Refinement:** **Break Down** decomposes epics into dependency-linked stories, and **Refine Spec** dispatches `@aria-lead` read-only against the codebase to populate verifiable Acceptance Criteria, touched files, and story points via `cadence_refine_issue`.
  - **Deterministic Pre-QA Verification Gate:** Automatically runs project build/test checks in the issue worktree before waking a QA Reviewer agent — bouncing failing tests straight back to the developer and saving expensive QA tokens.
  - **Native Headless Runners (Zero Herdr):** Direct subprocess execution for `claude`, `gemini`, `codex`, `pi`, `agy`, or custom CLIs with `cmd.Dir = worktree`, `Setpgid` process-group kill, scrubbed env, least-privilege per-provider API key injection, live structured `run_events`, exact token & USD spend rollup, and real budget circuit breakers.
  - **Approval ≠ Completion:** Independent QA Reviewers verify diffs & tests (`cadence_submit_qa_verdict`); `PASS` enqueues a durable merge rather than marking unmerged code done.
  - **Dedicated `.worktrees/_integration` Merge Queue & Bidirectional GitHub Sync:** Per-project async workers run pre/post-merge tests, atomically advance target refs via `git update-ref`, record verified `merged_sha`, auto-heal failures, consolidate completed Epics into **one GitHub PR** (`Closes #N`), import labeled GitHub Issues, and wake agents automatically from GitHub PR review comments.
  - **Outbound Human-in-the-Loop Webhooks:** Auto-formatted **Slack**, **Discord**, or **HMAC-SHA256 signed JSON** notifications on Needs Human escalations, Merge/Pre-QA failures, Epic PRs opened, and budget alerts (with SSRF/redirect guards and 1-click Test Notification).
  - **Inline Diff Review & Live Previews:** Per-file structured Diff Viewer with line-level comments + race-free ephemeral Preview Server (`$PORT` injected) with viewport toggles and persisted visual review pins.
- **Fleet Intelligence & Living Memory:** Measures **first-pass clean rate**, cost per clean story, story-shape friction digests, learned agent ranking, and recurrence-pruned project/global lessons.
- **Hardened Security by Default:** Local-first (`--auth local`) or multi-user team (`--auth team` Argon2id + `HttpOnly`/`SameSite`/`Secure` sessions + per-IP rate limit + same-origin CSRF check + strict CSP), versioned AES-256-GCM encryption (`rotate-key`, `self-test`), fail-closed HTTPS host allowlist, capability-scoped Git credential broker (`cadence git-credential`), online `VACUUM INTO` backups, and a 1:1 `TestAdversarial_*` threat-model suite ([SECURITY_THREAT_MODEL.md](SECURITY_THREAT_MODEL.md)).

---

## Quick Start

### 1. Local-First Solo Mode (Build from Source)
Requires Go `1.27+` and Node `22+` (for building the embedded UI and optional runtime CLI installs).

```bash
cd web && npm ci && npm run build && cd ..
CGO_ENABLED=0 go build -o bin/cadence ./cmd/cadence

# Start clean:
./bin/cadence serve --addr 127.0.0.1:8080

# Or start with a pre-seeded sample Enterprise project:
./bin/cadence serve --addr 127.0.0.1:8080 --seed
```
Open **http://127.0.0.1:8080**.

### 2. Multi-User Team Mode (Docker / Container)
Prebuilt multi-arch (`linux/amd64`, `linux/arm64`) images publish to GHCR on every release tag (`ghcr.io/fabianrwx/cadence:latest`), or you can build locally from [Dockerfile](Dockerfile). The container ships a non-root `node:22-bookworm-slim` runtime pre-configured for team mode (`CADENCE_AUTH_MODE=team`, `CADENCE_COOKIE_SECURE=true`, `CADENCE_TRUST_PROXY=true`, `CADENCE_DATA_DIR=/data`, automatic `$PORT` binding, and `HEALTHCHECK`).

```bash
# Run the published container image (or build locally with `docker build -t cadence:latest .`):
docker run -d \
  --name cadence \
  -p 8080:8080 \
  -v cadence-data:/data \
  -e CADENCE_CREDENTIAL_KEY="$(openssl rand -base64 32)" \
  -e CADENCE_COOKIE_SECURE=false \
  ghcr.io/fabianrwx/cadence:latest

# View the one-time admin setup token printed at startup:
docker logs cadence
```

Prebuilt static binaries (`linux`/`darwin`, `amd64`/`arm64`) with `checksums.txt` are also attached to every [GitHub Release](https://github.com/fabianrwx/cadence/releases).

1. Open Cadence in your browser, paste the **One-time admin setup token** from the container/terminal logs, and create your admin account.
2. In **Step 2**, click **Install CLI** for any coding agent CLIs you want (**Claude Code**, **Gemini CLI**, **OpenAI Codex**, **Pi**) and verify/save API keys (`ANTHROPIC_API_KEY`, `GEMINI_API_KEY`, `OPENAI_API_KEY`).
3. Invite teammates anytime from **Team** in the top bar using single-use expiring invite links, and add more CLIs or rotate keys anytime from **Runtimes**.

*(Prefer headless user creation? Run `./bin/cadence init-user --username admin --name "Engineering Lead" --password "your-strong-password"` before booting `serve --auth team`.)*

### 3. Operational CLI Commands
```bash
# Consistent online SQLite backup (mode 0600, excludes credential.key):
./bin/cadence backup --out /path/to/cadence-backup.db

# Verify credential encryption key against all stored Git & LLM provider secrets:
./bin/cadence self-test

# Atomic key rotation across Git PATs & provider vault keys (takes pre-rotation backup):
./bin/cadence rotate-key --dry-run
./bin/cadence rotate-key

# Daemon-proxied MCP stdio bridge (never opens a second SQLite connection):
./bin/cadence mcp --url http://127.0.0.1:8080/mcp --token <project-mcp-token>
```

For full container checklists, environment variables, MCP tool schemas, and restore/rotation runbooks, see the **[Documentation Manual](docs/getting-started.md)**.

---

## Development & Quality Gate

```bash
# Frontend dev server with HMR (proxies /api -> :8080)
cd web && npm run dev

# Full quality check (CI parity)
go vet ./...
go test ./... -race -count=1
CGO_ENABLED=0 go build ./...
```

See [AGENTS.md](AGENTS.md) for the **Analyze → Build → Harden → Test** engineering standard and [SECURITY_THREAT_MODEL.md](SECURITY_THREAT_MODEL.md) for security invariants.
