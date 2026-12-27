# Cadence

[![CI](https://github.com/fabianrwx/cadence/actions/workflows/ci.yml/badge.svg)](https://github.com/fabianrwx/cadence/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/fabianrwx/cadence?sort=semver)](https://github.com/fabianrwx/cadence/releases)
[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)
[![Go Version](https://img.shields.io/badge/Go-1.27+-00ADD8?logo=go&logoColor=white)](go.mod)

**Enterprise Jira-style Agentic Software Factory** — a single static Go binary with an embedded React + TypeScript + Tailwind UI where autonomous CLI coding agents (**Claude Code**, **Gemini CLI**, **OpenAI Codex**, **Pi**, **Antigravity `agy`**, or custom CLIs) execute the complete engineering lifecycle inside isolated Git worktrees.

---

## Download & Install

No Go or Node toolchain required — Cadence ships as a single static binary with the full React UI embedded inside.

### One-Line Install (macOS, Linux & Windows WSL2)
Downloads the latest release for your OS/CPU, verifies its SHA-256 against `checksums.txt`, and installs `cadence` to `/usr/local/bin` (or `~/.local/bin`):

```bash
curl -fsSL https://raw.githubusercontent.com/fabianrwx/cadence/main/scripts/install.sh | sh
```

Start Cadence locally and open **http://127.0.0.1:8080**:

```bash
cadence serve --addr 127.0.0.1:8080

# Or explore with a pre-seeded sample project:
cadence serve --addr 127.0.0.1:8080 --seed
```

*(Pin a version with `CADENCE_VERSION=v1.3.7` or pick a custom directory with `CADENCE_INSTALL_DIR=~/bin`.)*

### Prebuilt Binaries & Platforms

| Platform | Architecture | Download / Method |
|---|---|---|
| **macOS** (Apple Silicon) | `darwin/arm64` | [Latest Release](https://github.com/fabianrwx/cadence/releases/latest) (`cadence_*_darwin_arm64.tar.gz`) |
| **macOS** (Intel) | `darwin/amd64` | [Latest Release](https://github.com/fabianrwx/cadence/releases/latest) (`cadence_*_darwin_amd64.tar.gz`) |
| **Linux** (x86_64) | `linux/amd64` | [Latest Release](https://github.com/fabianrwx/cadence/releases/latest) (`cadence_*_linux_amd64.tar.gz`) |
| **Linux** (ARM64) | `linux/arm64` | [Latest Release](https://github.com/fabianrwx/cadence/releases/latest) (`cadence_*_linux_arm64.tar.gz`) |
| **Windows** | WSL2 or Docker | Run the 1-line installer inside **WSL2**, or run via **Docker Desktop** (`docker compose up -d`) — recommended so coding-agent CLIs (`claude`, `gemini`, `codex`), Git worktrees, and shell test suites work natively without Windows shell edge cases. |
| **Containers** (Multi-Arch) | `linux/amd64`, `linux/arm64` | `docker pull ghcr.io/fabianrwx/cadence:latest` |

> **Manual extraction (macOS / Linux):**
> ```bash
> tar -xzf cadence_*_<os>_<arch>.tar.gz cadence
> chmod +x cadence
> ./cadence serve --addr 127.0.0.1:8080
> ```

---

## Documentation Manual

| Guide | What It Covers |
|---|---|
| **[Getting Started & Initial Setup](docs/getting-started.md)** | Local solo install, Docker/container deployment, 2-step First-Run Onboarding (one-time startup token + Agent Runtimes & Language Toolchains), single-use team invite links, and cloning/syncing remote Git repos. |
| **[Agents, Runtimes & MCP Manual](docs/agents-and-runtimes.md)** | Persistent `/data/tools` CLI installer, `/data/mise` polyglot language toolchains (`Go`, `Python`, `uv`, `Rust`, `Bun`, `Java`), container env vars vs. encrypted API key vault, starter fleet presets, `@agent` directing, and all **13 MCP SDLC tools**. |
| **[Operations & Configuration Reference](docs/operations-and-configuration.md)** | Full environment variable reference, CLI subcommands, `/data` directory layout, autonomy modes, `.worktrees/_integration` merge queue, live previews, backups, and atomic key rotation. |
| **[Security Threat Model](SECURITY_THREAT_MODEL.md)** | Threat invariants (**T1–T13**) mapped 1:1 to executable `-race` regression tests. |
| **[Engineering Operating Manual](AGENTS.md)** | Architecture invariants and the mandatory Analyze → Build → Harden → Test quality gate. |
| **[Contributing](CONTRIBUTING.md) & [Security Policy](SECURITY.md)** | Local development workflow (`task build` / `task check`), PR guidelines, and private vulnerability reporting. |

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

- **Enterprise Jira Ergonomics (Light & Dark Mode):** Drag-and-drop Kanban Board with interactive Epic/Agent swimlanes, Backlog with Epics drawer, All Issues filterable/sortable table with bulk actions, context-aware **Needs Review** triage inbox, full Issue Detail view (inline Markdown spec with GFM tables, checkable Acceptance Criteria, Subtasks, Linked Issues, History audit trail), `Cmd+K` Command Palette, and live SSE push (zero polling loops).
- **Zero-Friction Onboarding, Persistent Runtimes & Repo Cloning:**
  - **2-Step First-Run Setup (`--auth team`):** Prints a 256-bit one-time admin setup token to container/terminal logs (eliminating open-setup race conditions), then walks admins through installing coding CLIs into persistent `<data-dir>/tools`, installing polyglot **Language & Build Toolchains** (`Go`, `Python`, `uv`, `Rust`, `Bun`, `Java`, `Node.js`) into persistent `<data-dir>/mise` (with `/data/cache/*` build caches and `build-essential` for `go test -race`), and configuring provider API keys (via container env vars or AES-256-GCM encrypted vault).
  - **Single-Use Team Invite Links:** Admins generate expiring `/invite/<token>` links from the **Team** modal so teammates register their own credentials without plaintext passwords in env vars.
  - **Local or Remote Git Cloning + Sync:** Create projects from an existing local checkout or clone directly from an HTTPS Git URL into managed `<data-dir>/repos/<key>` (with optional encrypted PAT, fail-closed host allowlisting, auto-detected default branch, and one-click **Sync from Remote**).
- **Lead Architect Chat & Human-Equivalent `@Agent` Directing:**
  - **Lead Architect Chat:** Dedicated repo-aware planning tab persisted per project with `--resume` session continuity, live tool streaming, collapsible tool-call summaries, and direct access to all 13 MCP tools to read specs (e.g. `requirements.md`) and create Epics, vertical stories, and DAG dependencies on demand.
  - **Live `@Agent` Directing:** Tag `@marcus-backend` or `@elena-frontend` inside any issue comment or inline diff line to immediately wake/resume (`--resume`) that agent inside the issue's Git worktree.
- **Closed-Loop Autonomous SDLC:**
  - **Live Mission Control ("Factory Floor"):** Side-by-side live agent stream consoles (`thought`, `tool_call`, `command`, `usage`), event filter pills, live token/USD tickers, mid-run `@agent` steering, 1-click Cancel, and expandable run transcripts.
  - **Live Epic Decomposition Console & One-Click Spec Refinement:** **Break Down** streams Lead Architect decomposition live (with Stop + token/cost tracking) into dependency-linked stories, and **Refine Spec** dispatches `@aria-lead` read-only against the codebase to populate verifiable Acceptance Criteria, touched files, and story points via `cadence_refine_issue`.
  - **Deterministic Pre-QA Verification Gate:** Automatically runs project build/test checks (`go test`, `cargo test`, `npm test`, `pytest`, or custom Test Command) in the issue worktree before waking a QA Reviewer agent — bouncing failing tests straight back to the developer and saving expensive QA tokens.
  - **Native Headless Runners & Strict MCP Isolation (Zero Herdr):** Direct subprocess execution for `claude`, `gemini`, `codex`, `pi`, `agy`, or custom CLIs with `cmd.Dir = worktree`, `Setpgid` process-group kill, scrubbed env, least-privilege per-provider API key injection, per-agent Git author identity, isolated Cadence-only MCP configs (`--strict-mcp-config` / `--allowed-mcp-server-names cadence` — never dirtying Git-tracked `.mcp.json`), live structured `run_events`, exact token/cache/USD spend rollup, and real budget circuit breakers.
  - **Approval ≠ Completion & QA-Owned Acceptance Criteria:** Independent QA Reviewers verify diffs & tests (`cadence_submit_qa_verdict`); `PASS` automatically checks off Acceptance Criteria and enqueues a durable merge, while QA-owned E2E stories can file linked Bugs on defects and route to Lead Architect sign-off.
  - **Dedicated `.worktrees/_integration` Merge Queue, One-Click Epic Merge & GitHub Sync:** Per-project async workers run pre/post-merge tests, atomically advance target refs via `git update-ref` (safely fast-forwarding clean local checkouts and cleaning up merged branches), record verified `merged_sha`, auto-heal failures, and consolidate completed Epics via one-click **Merge to `main`** or **Open GitHub PR** (`Closes #N`) with bidirectional GitHub Issue import & PR review comment handoffs.
  - **Outbound Human-in-the-Loop Webhooks:** Auto-formatted **Slack**, **Discord**, or **HMAC-SHA256 signed JSON** notifications on Needs Human escalations, Merge/Pre-QA failures, Epic PRs opened, and budget alerts (with SSRF/redirect guards and 1-click Test Notification).
  - **Inline Diff Review & Live Previews:** Per-file structured Diff Viewer with line-level comments + race-free ephemeral Preview Server (`$PORT` injected) with viewport toggles and persisted visual review pins.
- **Fleet Intelligence & Living Memory:** Measures **first-pass clean rate**, cost per clean story, story-shape friction digests, learned agent ranking, and recurrence-pruned project/global lessons.
- **Hardened Security by Default:** Local-first (`--auth local`) or multi-user team (`--auth team` Argon2id + `HttpOnly`/`SameSite`/`Secure` sessions + per-IP rate limit + same-origin CSRF check + strict CSP), versioned AES-256-GCM encryption (`rotate-key`, `self-test`), fail-closed HTTPS host allowlist, capability-scoped Git credential broker (`cadence git-credential`), online `VACUUM INTO` backups, and a 1:1 `TestAdversarial_*` threat-model suite ([SECURITY_THREAT_MODEL.md](SECURITY_THREAT_MODEL.md)).

---

## Quick Start

### 1. Local-First Solo Mode (Prebuilt Binary or Build from Source)
The fastest way is the [one-line binary installer](#download--install) above (`cadence serve --addr 127.0.0.1:8080`).

To build from source instead (requires Go `1.27+` and Node `22+`):

```bash
cd web && npm ci && npm run build && cd ..
CGO_ENABLED=0 go build -o bin/cadence ./cmd/cadence

# Start clean:
./bin/cadence serve --addr 127.0.0.1:8080

# Or start with a pre-seeded sample Enterprise project:
./bin/cadence serve --addr 127.0.0.1:8080 --seed
```
Open **http://127.0.0.1:8080**.

### 2. Multi-User Team Mode (Docker or Binary)
Prebuilt multi-arch (`linux/amd64`, `linux/arm64`) images publish to GHCR on every release tag (`ghcr.io/fabianrwx/cadence:latest`), or you can build locally from [Dockerfile](Dockerfile). The container ships a non-root `node:22-bookworm-slim` runtime pre-configured for team mode (`CADENCE_AUTH_MODE=team`, `CADENCE_COOKIE_SECURE=true`, `CADENCE_TRUST_PROXY=true`, `CADENCE_DATA_DIR=/data`, automatic `$PORT` binding, and `HEALTHCHECK`).

**With Docker Compose:**
```bash
cp .env.example .env
# Edit .env to set CADENCE_CREDENTIAL_KEY="$(openssl rand -base64 32)"
docker compose up -d

# View the one-time admin setup token printed at startup:
docker compose logs cadence
```

**Or directly with the binary (Linux / macOS server, no Docker):**
```bash
# Behind an HTTPS reverse proxy (Caddy, Nginx, Cloudflare, ALB) — recommended for teams:
CADENCE_CREDENTIAL_KEY="$(openssl rand -base64 32)" \
cadence serve \
  --addr 0.0.0.0:8080 \
  --auth team \
  --cookie-secure \
  --trust-proxy \
  --data-dir /var/lib/cadence

# Trusted LAN / local testing over plain HTTP (omits --cookie-secure):
cadence serve --addr 0.0.0.0:8080 --auth team --data-dir ~/.config/cadence
```

1. Open Cadence in your browser, paste the **One-time admin setup token** from the container/terminal logs, and create your admin account.
2. In **Step 2**, click **Install CLI** for any coding agent CLIs you want (**Claude Code**, **Gemini CLI**, **OpenAI Codex**, **Pi**) and verify/save API keys (`ANTHROPIC_API_KEY`, `GEMINI_API_KEY`, `OPENAI_API_KEY`).
3. Invite teammates anytime from **Team** in the top bar using single-use expiring invite links, and add more CLIs or rotate keys anytime from **Runtimes**.

*(Prefer headless user creation? Run `cadence init-user --username admin --name "Engineering Lead" --password "your-strong-password"` before booting `serve --auth team`.)*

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

See [CONTRIBUTING.md](CONTRIBUTING.md) for local setup (`task build`, `task check`), [AGENTS.md](AGENTS.md) for the **Analyze → Build → Harden → Test** engineering standard, and [SECURITY.md](SECURITY.md) / [SECURITY_THREAT_MODEL.md](SECURITY_THREAT_MODEL.md) for security invariants.

---

## License

Licensed under the [Apache License, Version 2.0](LICENSE).
