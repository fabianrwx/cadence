# Operations & Configuration Reference

Complete reference for environment variables, CLI subcommands, persistent storage layout, workflow governance, backups, and secret key rotation.

---

## 1. Persistent Data Directory Layout

All state lives inside `CADENCE_DATA_DIR` (defaults to `~/.config/cadence` locally, or `/data` in Docker):

```text
<data-dir>/
├── cadence.db          # SQLite WAL database (issues, epics, runs, users, invites, audit log, encrypted secrets)
├── cadence.db-wal      # SQLite WAL journal
├── cadence.db-shm      # SQLite WAL shared-memory index
├── credential.key      # Auto-generated mode-0600 AES-256-GCM key (used only when CADENCE_CREDENTIAL_KEY env var is unset)
├── repos/              # Cadence-managed Git clones (<data-dir>/repos/<project-slug>)
└── tools/              # Cadence-managed coding agent CLIs (<data-dir>/tools/node_modules/.bin/*)
```

> **Important:** Always mount `<data-dir>` (e.g., `/data`) on a persistent volume in container deployments. Never commit `credential.key` to Git or store it alongside SQLite backups.

---

## 2. Environment Variables Reference

### Server & Auth
| Variable | Default | Description |
|---|---|---|
| `CADENCE_DATA_DIR` | `~/.config/cadence` (`/data` in Docker) | Root directory for SQLite DB, `credential.key`, managed repos, and managed tools. |
| `CADENCE_ADDR` | `127.0.0.1:8080` (or `0.0.0.0:$PORT` if `PORT` is set) | Explicit HTTP listen address (`host:port`). Overrides `PORT`. |
| `PORT` | *(unset; `8080` in Docker)* | Standard container port env var. When set (and `CADENCE_ADDR` / `--addr` are not set), Cadence binds `0.0.0.0:$PORT`. |
| `CADENCE_AUTH_MODE` | `local` (`team` in Docker) | `local` (single-user localhost) or `team` (multi-user sessions + startup setup token + managed clone path enforcement). |
| `CADENCE_COOKIE_SECURE` | `false` (`true` in Docker) | Sets the `Secure` attribute on session cookies (`1`/`true`/`yes`/`on`). Keep enabled behind HTTPS. |
| `CADENCE_TRUST_PROXY` | `false` (`true` in Docker) | Extracts per-client IP from `CF-Connecting-IP` / `X-Forwarded-For` / `X-Real-IP` for login rate limiting behind reverse proxies. |

### Encryption & Git Security
| Variable | Default | Description |
|---|---|---|
| `CADENCE_CREDENTIAL_KEY` | *(falls back to `<data-dir>/credential.key`)* | 256-bit secret key (base64url 32 bytes or passphrase-derived) for AES-256-GCM encryption of Git PATs and LLM provider vault keys. |
| `CADENCE_ALLOW_INSECURE_HOSTS` | `false` | Opt-in (`true`) to allow plain `http://` entries in Git `allowed_hosts` and clone URLs (intended for local/private network testing only). |
| `CADENCE_ALLOW_HOST_WILDCARDS` | `false` | Opt-in (`true`) to allow leading-label wildcard hosts like `https://*.corp.internal` in `allowed_hosts`. |

### Agent Providers & MCP
| Variable | Default | Description |
|---|---|---|
| `ANTHROPIC_API_KEY` | *(optional)* | Passed to `claude` and `pi` agent runs. Takes precedence over vault key. |
| `GEMINI_API_KEY` | *(optional)* | Passed to `gemini`, `pi`, and `agy` agent runs. Takes precedence over vault key. |
| `OPENAI_API_KEY` | *(optional)* | Passed to `codex` and `pi` agent runs. Takes precedence over vault key. |
| `CADENCE_MCP_TOKEN` | *(unset)* | Default token read by `cadence mcp` stdio bridge when `--token` is omitted. |
| `CADENCE_MCP_COMMAND` | *(resolved executable path)* | Optional override for the `cadence` command written into `.mcp.json` and local git credential helpers. |
| `CADENCE_GITHUB_API_URL` | `https://api.github.com` | Optional override for GitHub Enterprise Server REST API endpoints during bidirectional issue & PR sync. |

---

## 3. CLI Subcommands Reference

```text
usage: cadence <serve|init-user|backup|mcp|git-credential|rotate-key|self-test|version> [flags]
```

### `cadence serve`
Runs the HTTP control plane, embedded SPA, SSE event bus, MCP endpoint, autonomous orchestrator, merge reconciler, preview proxy, and internal Git credential broker.
```bash
cadence serve \
  [--addr 127.0.0.1:8080] \
  [--data-dir ~/.config/cadence] \
  [--auth local|team] \
  [--cookie-secure] \
  [--trust-proxy] \
  [--seed]

# Example — Multi-user team mode behind an HTTPS reverse proxy:
CADENCE_CREDENTIAL_KEY="<base64-32-byte-key>" \
cadence serve --addr 0.0.0.0:8080 --auth team --cookie-secure --trust-proxy --data-dir /var/lib/cadence
```

### `cadence init-user`
Creates an admin account directly in SQLite (optional headless alternative to the browser one-time setup token flow).
```bash
cadence init-user \
  [--data-dir /data] \
  --username admin \
  --name "Engineering Lead" \
  [--email lead@company.com] \
  --password "your-strong-password"
```

### `cadence backup`
Takes an online, transactionally consistent SQLite snapshot using `VACUUM INTO` (mode `0600`). Intentionally excludes `credential.key` so a stolen backup alone cannot decrypt stored secrets.
```bash
cadence backup [--data-dir /data] --out /backups/cadence-2026-12-20.db
```

### `cadence self-test`
Verifies that the active encryption key (`CADENCE_CREDENTIAL_KEY` or `<data-dir>/credential.key`) cleanly decrypts **every** stored project Git credential and **every** stored LLM provider API key.
```bash
cadence self-test [--data-dir /data]
```

### `cadence rotate-key`
Atomically rotates the AES-256-GCM master key across all stored project Git PATs and LLM provider API keys. Always writes a pre-rotation `VACUUM INTO` backup (`cadence.pre-rotate-<timestamp>.db`) before mutating the database.
```bash
# Preview what would be rotated without modifying disk or DB:
cadence rotate-key [--data-dir /data] --dry-run

# Rotate to a freshly generated key (writes new credential.key when using file mode):
cadence rotate-key [--data-dir /data]

# Rotate to an explicit base64url 32-byte key (e.g., before updating CADENCE_CREDENTIAL_KEY env var):
cadence rotate-key [--data-dir /data] --new-key "<base64url-32-byte-key>"

# Break-glass: wipe all stored Git & provider credentials if the old key was lost:
cadence rotate-key [--data-dir /data] --revoke-all
```

### `cadence mcp`
Runs a lightweight stdio JSON-RPC bridge forwarding MCP tool calls to a running Cadence daemon's `/mcp` HTTP endpoint (never opens a second SQLite handle).
```bash
cadence mcp --url http://127.0.0.1:8080/mcp --token <project-mcp-token>
```

### `cadence git-credential`
Internal Git credential helper invoked automatically by Git inside agent worktrees to exchange a per-run `CADENCE_GIT_CAPABILITY` token with Cadence's loopback broker.

---

## 4. Workflow Governance, Merge Queue & Live Previews

Configure per-project governance under **Project Settings → Workflow & Budgets**:

- **Autonomy Modes:**
  - `manual` — Every QA-approved issue waits for a human click to enqueue merge.
  - `risk_gated` *(default)* — Auto-enqueues low-risk QA-approved issues; holds sensitive paths matching `protected_globs` (migrations, dependency manifests, auth/security files) for human approval.
  - `full_auto` — Automatically enqueues every QA-approved issue.
- **Dedicated `.worktrees/_integration` Merge Queue:**
  - Never mutates your primary checkout.
  - Runs your configured **Pre/Post-Merge Test Command** (or auto-detects `go test`, `npm test`, `pytest`, `cargo test`), atomically advances the target branch via `git update-ref`, records a verified `merged_sha`, and transitions the issue to `done` **only after merge verification succeeds**.
  - On merge/test failure, dispatches bounded auto-heal attempts (`max_heal_attempts`) before escalating to the **Needs Review** inbox.
- **Epic PR Consolidation:**
  - Completed epics consolidate all merged story branches onto one epic integration branch (`cadence/epic-...`), push via host-allowlisted HTTPS credentials, and open a single GitHub PR with live merge-state sync.
- **Ephemeral Live Previews:**
  - Configure a **Preview Command** (e.g., `npm run dev -- --port $PORT` or `go run ./cmd/web --addr 127.0.0.1:$PORT`).
  - Inside any issue's Detail modal, click **Start Preview** to launch a race-free, port-reserved preview process inside that issue's worktree, served through Cadence's authenticated same-origin `/previews/<issue-key>/` reverse proxy (`X-Frame-Options: SAMEORIGIN`, `frame-ancestors 'self'`).

---

## 5. Backup, Restore & Key Rotation Runbook

1. **Routine Backup:**
   ```bash
   cadence backup --data-dir /data --out /backups/cadence-$(date +%Y%m%d).db
   ```
   Store `CADENCE_CREDENTIAL_KEY` separately in your secret manager (never inside the same bucket as DB backups).
2. **Restore:**
   - Stop Cadence.
   - Copy the backup `.db` file to `<data-dir>/cadence.db` (remove stale `.db-wal` / `.db-shm` files if present).
   - Ensure the matching `CADENCE_CREDENTIAL_KEY` (or `credential.key`) is mounted.
   - Run `cadence self-test --data-dir /data` to verify all encrypted credentials decrypt cleanly before starting `cadence serve`.
3. **Zero-Surprise Key Rotation (Env-Var Secret Manager Flow):**
   - Generate a new 32-byte base64url key: `NEW_KEY=$(openssl rand -base64 32 | tr '+/' '-_' | tr -d '=')`
   - Stop Cadence, run `cadence rotate-key --data-dir /data --new-key "$NEW_KEY"`.
   - Update `CADENCE_CREDENTIAL_KEY="$NEW_KEY"` in your host's secret manager.
   - Verify with `CADENCE_CREDENTIAL_KEY="$NEW_KEY" cadence self-test --data-dir /data` and restart Cadence.
