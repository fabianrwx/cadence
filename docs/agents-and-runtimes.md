# Agents, Runtimes & MCP Manual

Cadence executes real headless coding agent CLIs inside isolated Git worktrees — no TUI scraping, no external orchestrator daemon, and no mock token estimates.

---

## 1. How Agent Execution Works

When an issue is dispatched (manually, via **Auto-Dispatch Ready**, via `@agent` comment, or automatically by the autonomous QA/rework loop):

1. **Isolated Worktree:** Cadence creates or reuses a linked Git worktree under `<repo>/.worktrees/<issue-key>` on branch `cadence/<issue-key>-<slug>` and adds `.worktrees/` to `.git/info/exclude` (never modifying committed `.gitignore`).
2. **Scrubbed Subprocess Environment:** `runner.ScrubbedEnv` constructs a strict allowlisted child environment (`PATH`, `HOME`, Go toolchain vars, proxy/cert vars, and provider vars) while stripping daemon secrets (`CADENCE_CREDENTIAL_KEY`, `SESSION_SECRET`).
3. **Managed Tools Resolution:** If a CLI is installed in `<data-dir>/tools/node_modules/.bin`, Cadence resolves that executable directly and prepends `<data-dir>/tools/node_modules/.bin` to the subprocess `PATH`.
4. **Scoped Credentials:**
   - **LLM API Keys:** Container env vars take precedence; otherwise, Cadence decrypts vault keys **strictly for the agent's matching provider** (`ANTHROPIC_API_KEY` only for `claude`/`pi`, `OPENAI_API_KEY` only for `codex`/`pi`, `GEMINI_API_KEY` only for `gemini`/`pi`/`agy`).
   - **Private Git Repos:** Cadence mints a short-lived, bounded-use, host-pinned capability token (`CADENCE_GIT_CAPABILITY`) served over loopback by `/internal/git-credential` via `cadence git-credential`.
5. **Structured Streaming & Telemetry:** Cadence parses NDJSON events from stdout in real time, persists `run_events`, streams them over SSE to the UI, rolls up real `tokens_in`, `tokens_out`, `cache_read_tokens`, and `cost_usd` onto the issue, and enforces per-issue and per-project USD budget circuit breakers.
6. **Process Group Cleanup:** Every agent runs with `Setpgid: true`. Canceling a run or hitting the run timeout sends `SIGTERM`/`SIGKILL` to the entire child process group so no orphan compilers or test runners survive.

---

## 2. Built-In Agent Runtime Catalog

Admins manage runtimes from **Step 2 of First-Run Setup** or anytime via **Runtimes** in the top navigation bar.

| Runtime ID | Display Name | Binary | Managed npm Package | Required API Key Env Var(s) | Headless Invocation |
|---|---|---|---|---|---|
| `claude` | **Claude Code** | `claude` | `@anthropic-ai/claude-code` | `ANTHROPIC_API_KEY` | `claude -p <prompt> --output-format stream-json --verbose --dangerously-skip-permissions [--model] [--resume] [--mcp-config]` |
| `gemini` | **Gemini CLI** | `gemini` | `@google/gemini-cli` | `GEMINI_API_KEY` | `gemini -p <prompt> --output-format stream-json --yolo [--model] [--resume]` (+ auto `.gemini/settings.json` MCP config) |
| `codex` | **OpenAI Codex CLI** | `codex` | `@openai/codex` | `OPENAI_API_KEY` | `codex exec --json --full-auto [--model] <prompt>` |
| `pi` | **Pi Coding Agent** | `pi` | `@mariozechner/pi-coding-agent` | Any 1 of `ANTHROPIC_API_KEY`, `OPENAI_API_KEY`, `GEMINI_API_KEY` | `pi -p --mode json [--model] <prompt>` |
| `agy` | **Antigravity CLI** | `agy` | *(Host-detected on `PATH`)* | Local Antigravity account sign-in (or `GEMINI_API_KEY`) | `agy -p <prompt> --output-format stream-json --dangerously-skip-permissions [--model] [--resume]` |
| `custom` | **Custom CLI** | Custom | *(User-configured)* | Depends on binary | `<cli_command> <prompt>` |

### Security of Runtime Installs
- Only the hardcoded allowlist above can be installed or removed from the UI — arbitrary npm package names and shell strings are rejected (`400 Bad Request`).
- Installs execute directly via `npm install --prefix <data-dir>/tools --no-audit --no-fund -- <package>` (no shell wrapper), with `Setpgid` timeout cleanup, per-runtime concurrency locking (`409 Conflict` on double-click), scrubbed installer env, and `agent_runtime_install` / `agent_runtime_uninstall` entries in `audit_events`.
- Because packages install into `<data-dir>/tools`, they persist across container restarts and image redeploys as long as `/data` is mounted as a persistent volume.
- For immutable image builds with zero runtime downloads, pass `--build-arg INSTALL_CLIS="..."` to `docker build`. Cadence automatically detects pre-baked binaries on `PATH`.

---

## 2b. Persistent Language & Build Toolchains (`mise`)

Cloned repositories need their language SDKs (Go, Python, Rust, Bun, Java, etc.) on `PATH` so both coding agents and Cadence's Pre-QA / Merge test gates can build and run tests.

- **Pre-installed in the official Docker image:** `node` 22, `git`, `build-essential` (`gcc`/`make`, required for `go test -race` and CGo), and **`mise`** (a lightweight polyglot toolchain manager).
- **One-click UI installs into `/data/mise`:** Open **Step 2 of First-Run Setup** or **Runtimes** in the top bar and click **Install** next to any allowlisted toolchain (`Go`, `Python`, `uv`, `Rust`, `Bun`, `Java`, `Node.js`), optionally pinning a version (e.g. `1.24.2`, `3.12`, `temurin-21`).
- **Survives container redeploys:** Installed SDKs live in `/data/mise` (with shims in `/data/mise/shims` prepended to `PATH`), and language build caches live on `/data` (`GOPATH=/data/go`, `GOCACHE=/data/cache/go-build`, `GOMODCACHE=/data/cache/go-mod`, `CARGO_HOME=/data/cache/cargo`, `UV_CACHE_DIR=/data/cache/uv`, `npm_config_cache=/data/cache/npm`).
- **Optional build-time baking:** Pass `--build-arg INSTALL_TOOLCHAINS="go@latest python@latest"` to `docker build` to bake SDKs into `/opt/cadence/mise` (symlinked into `/usr/local/bin`) so they remain available even when `/data` is mounted as a fresh empty volume.
- **Security:** Only the hardcoded allowlist and strictly validated version strings (`latest`, `lts`, semver, or `temurin-21`) are accepted; installs run without a shell using `Setpgid` cleanup, per-toolchain locking (`409 Conflict`), and `audit_events` logging.

---

## 3. Provider API Keys: Env Vars vs. Encrypted Vault

Cadence supports two ways to supply `ANTHROPIC_API_KEY`, `GEMINI_API_KEY`, and `OPENAI_API_KEY`:

1. **Container / Host Environment Variables (takes precedence):**
   - Set `ANTHROPIC_API_KEY`, `GEMINI_API_KEY`, and/or `OPENAI_API_KEY` in your container runtime or shell environment.
   - Cadence automatically detects them and displays **`CONFIGURED VIA ENV`** in **Runtimes**. No key material is stored in SQLite.
2. **Cadence Encrypted Vault (zero-restart alternative):**
   - Open **Runtimes**, paste a key into the write-only password input, and click **Save Key**.
   - Keys are encrypted at rest with versioned AES-256-GCM (`CADENCE_CREDENTIAL_KEY`) inside SQLite's `provider_credentials` table, never returned by any API endpoint, never written to audit logs, and rotated automatically by `cadence rotate-key`.
   - Only the three allowlisted env var names are accepted; attempts to set arbitrary variables (e.g., `LD_PRELOAD`, `PATH`) are rejected with `400 Bad Request`.

### Cost & Subscription Guidance
- **Local workstation (`--auth local`):** Using already-logged-in local CLIs (`agy`, `claude`, `codex`, `gemini`) leverages your existing personal developer subscriptions directly.
- **Shared cloud container (`--auth team`):** Use pay-as-you-go API keys (`ANTHROPIC_API_KEY`, `OPENAI_API_KEY`, `GEMINI_API_KEY`) rather than interactive personal OAuth logins so parallel runs don't stall on consumer quota caps or token refresh prompts. Configure **Project Budget Limit ($)** and **Default Issue Budget ($)** in **Project Settings → Workflow & Budgets**, and assign faster/cheaper models to routine tasks while reserving frontier models for Lead Architect decomposition, QA review, and security review.

---

## 4. Starter AI Engineering Fleet & Directing

When creating a project with **Seed starter AI engineering team** enabled, Cadence provisions six specialized agents (all editable/toggleable under **Agents**):

| Handle | Name | Role | Discipline | Default Provider |
|---|---|---|---|---|
| `@aria-lead` | Aria (Lead Architect) | `lead` | `fullstack` | `claude` |
| `@marcus-backend` | Marcus (Backend) | `developer` | `backend` | `claude` |
| `@elena-frontend` | Elena (Frontend) | `developer` | `frontend` | `agy` |
| `@sora-qa` | Sora (QA Reviewer) | `reviewer` | `qa` | `claude` |
| `@devon-devops` | Devon (DevOps) | `developer` | `devops` | `codex` |
| `@kira-security` | Kira (Security) | `reviewer` | `security` | `claude` |

### Human-Equivalent `@Agent` Directing
- Mention any agent handle (e.g., `@marcus-backend add an idempotency test for duplicate webhooks`) in an issue comment or inline diff review line.
- Cadence immediately dispatches (or resumes via `--resume` when supported) that agent inside the issue's worktree with the exact comment context and file/line anchor.

---

## 5. Model Context Protocol (MCP) Server

Cadence exposes **13 typed SDLC tools** pinned to one project via a bearer project API token.

### Connecting Agents via Streamable HTTP or Stdio Bridge
1. Open **Project Settings → MCP & Agent API** and click **Rotate / Generate Project MCP Token**.
2. Cadence atomically updates `<project-root>/.mcp.json` (or gives you the exact URL + bearer token).
3. For CLIs that prefer stdio MCP servers without opening a second SQLite connection (avoiding WAL lock contention), use the daemon-proxied stdio bridge:
   ```bash
   cadence mcp --url http://127.0.0.1:8080/mcp --token <project-mcp-token>
   ```

### Built-In MCP Tool Catalog
| Tool | Purpose |
|---|---|
| `cadence_list_board` | List all issues on the project's board. |
| `cadence_get_issue` | Fetch full issue spec, acceptance criteria, and comments by key (e.g., `CORE-42`). |
| `cadence_create_epic` | Create a new Epic with an automated integration branch. |
| `cadence_create_issue` | Create a Story, Task, Bug, or Spike with discipline, priority, points, and epic link. |
| `cadence_add_dependency` | Add a cycle-safe, same-project prerequisite dependency (`blocks`). |
| `cadence_refine_issue` | Enrich an issue's description, verifiable acceptance criteria, story points, and discipline without mutating status (used by **Refine Spec**). |
| `cadence_claim_issue` | Atomically claim a `backlog`/`todo` issue for an agent handle. |
| `cadence_submit_for_review` | Transition an `in_progress` issue to `in_review` (rejects empty/uncommitted branches). |
| `cadence_submit_qa_verdict` | Submit independent QA verdict (`PASS` queues merge; `CHANGES_REQUESTED` returns to dev or escalates after `max_rework_rounds`). |
| `cadence_report_blocked` | Escalate an issue to `escalated` / Inbox requiring human intervention. |
| `cadence_post_comment` | Post a markdown comment or inline diff file/line note on an issue. |
| `cadence_record_memory` | Save a durable engineering lesson into Cadence's Living Memory Fabric. |
| `cadence_list_memories` | Retrieve effective project and globally promoted engineering lessons. |
