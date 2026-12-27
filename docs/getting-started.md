# Getting Started & Initial Setup Manual

This guide walks through installing Cadence locally or in a container, completing the two-step first-run onboarding flow, inviting your team, and connecting your first Git repository.

---

## 1. Choose Your Deployment Mode

Cadence ships as a single static Go binary with an embedded React UI and supports two authentication modes:

| Mode | Flag / Env | Best For | Auth & Clone Policy |
|---|---|---|---|
| **Local-First Solo** | `--auth local` (default) | Individual developer workstation | Auto-signed in as local admin on `127.0.0.1`; allows cloning to default `<data-dir>/repos/<key>` or custom local paths; uses your already-installed local CLIs (`claude`, `agy`, `gemini`, `codex`, `pi`). |
| **Multi-User Team** | `--auth team` or `CADENCE_AUTH_MODE=team` | Shared servers, VMs, and cloud containers | Deny-by-default session auth (Argon2id + `HttpOnly`/`SameSite=Lax`/`Secure` cookies); one-time startup admin setup token; single-use team invite links; clone paths strictly confined to `<data-dir>/repos/<key>`. |

---

## 2. Option A — Install the Prebuilt Binary (macOS, Linux & WSL2)

No Go or Node toolchain is required to run Cadence locally. The installer script detects your OS/CPU, fetches the latest [GitHub Release](https://github.com/fabianrwx/cadence/releases/latest), verifies its SHA-256 against `checksums.txt`, and installs `cadence`:

```bash
curl -fsSL https://raw.githubusercontent.com/fabianrwx/cadence/main/scripts/install.sh | sh

# Start Cadence in local solo mode:
cadence serve --addr 127.0.0.1:8080

# (Optional) Start with a pre-seeded demo project to explore the UI:
cadence serve --addr 127.0.0.1:8080 --seed
```

Open **http://127.0.0.1:8080** in your browser.

> **Windows users:** Run the one-line installer inside **WSL2** (recommended) or use **Docker Desktop** (Option C below) so coding-agent CLIs, Git worktrees, and shell test commands work seamlessly.

### Or Build from Source

Requires **Go 1.27+**, **Node.js 22+**, and **Git**:

```bash
# 1. Build the embedded React SPA
cd web && npm ci && npm run build && cd ..

# 2. Build the single static Go binary
CGO_ENABLED=0 go build -o bin/cadence ./cmd/cadence

# 3. Start Cadence in local solo mode
./bin/cadence serve --addr 127.0.0.1:8080
```

---

## 3. Option B — Run the Binary in Team Mode (VM / Shared Host / LAN)

If you installed the prebuilt `cadence` binary directly on a Linux VM, Mac Mini, or shared host (without Docker), pass `--auth team` and bind `0.0.0.0:8080`:

```bash
# Production behind an HTTPS reverse proxy (Caddy, Nginx, Cloudflare Tunnel, ALB):
export CADENCE_CREDENTIAL_KEY="$(openssl rand -base64 32)"   # persist this in your secret manager / systemd unit
cadence serve \
  --addr 0.0.0.0:8080 \
  --auth team \
  --cookie-secure \
  --trust-proxy \
  --data-dir /var/lib/cadence
```

For quick testing on a trusted private LAN over plain HTTP (no TLS reverse proxy yet), omit `--cookie-secure` so browsers accept session cookies over `http://<lan-ip>:8080`:

```bash
cadence serve --addr 0.0.0.0:8080 --auth team --data-dir ~/.config/cadence
```

> **Firewall & HTTPS notes:**
> - **Host firewall:** If other devices on your LAN cannot reach `http://<host-ip>:8080`, allow port `8080` from your local subnet only — e.g. on Linux with `ufw`: `sudo ufw allow from 192.168.0.0/24 to any port 8080 proto tcp`.
> - **TLS for real teams:** Never expose plain HTTP on untrusted Wi-Fi or the public internet. Put TLS in front of Cadence (Caddy, Nginx, Tailscale, or a reverse proxy) and enable `--cookie-secure --trust-proxy`.

---

## 4. Option C — Deploy with Docker / Containers (Team Mode)

The included [Dockerfile](../Dockerfile) builds a multi-stage `node:22-bookworm-slim` image containing:
- The static `cadence` binary (`/usr/local/bin/cadence`)
- Node.js 22 + `npm` (for persistent runtime CLI installation into `/data/tools`)
- `git`, `curl`, `ca-certificates`, and `tzdata`
- Non-root user `cadence` (UID `10001`) owning `/data`

### Default Container Environment
| Variable | Default in Dockerfile | Purpose |
|---|---|---|
| `CADENCE_DATA_DIR` | `/data` | Persistent storage for `cadence.db`, cloned repos (`/data/repos`), and installed CLIs (`/data/tools`). |
| `CADENCE_AUTH_MODE` | `team` | Enables multi-user sessions and first-run admin setup token. |
| `CADENCE_COOKIE_SECURE` | `true` | Marks session cookies `Secure` (set `false` only for plain-HTTP localhost testing). |
| `PORT` | `8080` | Automatically binds `0.0.0.0:$PORT` on platforms that inject `PORT` dynamically. |

### Pull Published Image or Build with Docker
```bash
# Option 1: Pull the prebuilt multi-arch image from GHCR (published on v* releases)
docker pull ghcr.io/fabianrwx/cadence:latest

# Option 2: Build locally from source
docker build -t cadence:latest .

# (Optional) Pre-bake coding CLIs into the image at build time:
docker build \
  --build-arg INSTALL_CLIS="@anthropic-ai/claude-code @google/gemini-cli" \
  -t cadence:latest .

# Generate a 256-bit credential encryption key (store in your host's secret manager)
openssl rand -base64 32

# Run with a persistent volume at /data
docker run -d \
  --name cadence \
  -p 8080:8080 \
  -v cadence-data:/data \
  -e CADENCE_CREDENTIAL_KEY="<your-generated-key>" \
  -e CADENCE_COOKIE_SECURE=false \
  ghcr.io/fabianrwx/cadence:latest
```

> **Production container checklist:**
> 1. **Mount a persistent volume at `/data`** so your SQLite database (`cadence.db`), cloned repositories (`/data/repos`), and installed agent CLIs (`/data/tools`) survive redeploys.
> 2. **Set `CADENCE_CREDENTIAL_KEY`** as an environment secret so encrypted Git PATs and LLM provider API keys remain decryptable across container restarts.
> 3. **Keep `CADENCE_COOKIE_SECURE=true`** whenever Cadence sits behind HTTPS / TLS termination (the default in the Dockerfile).
> 4. **Optionally set LLM provider API keys** (`ANTHROPIC_API_KEY`, `GEMINI_API_KEY`, `OPENAI_API_KEY`) as container env vars — or configure them later in Step 2 via Cadence's encrypted vault.

---

## 5. Two-Step First-Run Onboarding (Team Mode)

When Cadence starts in `team` mode with an empty `users` table, it automatically protects initial setup with a cryptographically random **one-time startup token** (256-bit, held in memory only, never written to env vars or disk).

### Step 1 — Claim the Initial Admin Account
1. Inspect your container or terminal startup logs (`docker logs cadence`):
   ```text
   ================================================================
   Cadence first-run admin setup required (no users exist yet).
   One-time admin setup token: <random-token>
   Open Cadence in your browser and paste this token to create your
   initial admin account. This token is invalidated after one use.
   ================================================================
   ```
2. Open Cadence in your browser — it automatically displays **First-Run Admin Setup**.
3. Paste the **One-Time Setup Token**, choose your **Username**, **Display Name**, **Email**, and **Password** (minimum 8 characters), and click **Create Admin Account**.
4. Cadence atomically creates your `admin` account, permanently invalidates the setup token, signs you in with an `HttpOnly` session cookie, and transitions straight to Step 2.

*(For automated headless provisioning, you can also run `cadence init-user --username admin --name "Admin" --password "..."` before first start — when at least one user already exists, no setup token is generated.)*

### Step 2 — Configure Agent Runtimes & API Keys
Right after Step 1, Cadence presents **Configure Agent Runtimes & API Keys** (you can complete it immediately or click **Skip for now** and return anytime via **Runtimes** in the top header):

1. **Install Coding Agent CLIs:** Click **Install CLI** on any runtime you want (**Claude Code**, **Gemini CLI**, **OpenAI Codex CLI**, **Pi Coding Agent**). Cadence installs it into `<data-dir>/tools` so it persists across restarts. Any CLI already on `PATH` (including **Antigravity `agy`** locally) is auto-detected.
2. **Verify or Save API Keys:**
   - If you already set `ANTHROPIC_API_KEY`, `GEMINI_API_KEY`, or `OPENAI_API_KEY` in your container environment, Cadence shows **`CONFIGURED VIA ENV`** automatically.
   - Otherwise, you can paste a key into the write-only **Encrypted in Vault** input (AES-256-GCM encrypted at rest, injected strictly into runs for its matching provider, zero container restart required).
3. Click **Continue to Cadence**.

See [Agents, Runtimes & MCP Manual](agents-and-runtimes.md) for deep details on CLI runners, provider scoping, and cost controls.

---

## 6. Inviting Teammates (Admin-Only)

Never share admin credentials or put teammate passwords in environment variables.

1. Click **Team** in the top navigation bar (visible to `admin` users in `team` mode).
2. Under **Generate Single-Use Invite Link**, choose a role (`Member` or `Admin`), optionally enter the teammate's email, pick an expiration (`24 hours`, `3 days`, or `7 days`), and click **Create Invite Link**.
3. Copy the generated one-time URL (`https://<your-host>/invite/<token>`) and send it to your teammate.
   - Only the SHA-256 hash of the token is stored in SQLite; the raw link is displayed once.
4. When your teammate opens the link, Cadence verifies the invite, pre-fills their email, and lets them choose their own username and password. Once accepted, the invite is atomically marked **`USED`** and cannot be replayed.
5. Admins can revoke unused invites, promote/demote roles (`Admin` ↔ `Member`), reset a locked-out teammate's password (revoking all of their active sessions), or remove team members from the **Team** modal. Any signed-in user can also click their avatar in the top header to change their own password.
6. In `team` mode, only `admin` users can create/delete projects, modify server-executed commands (`test_command`, `preview_command`, `cli_command`), manage Git credentials, or install/configure agent runtimes; `member` users can freely manage Epics, Issues, Reviews, Previews, and `@agent` runs.

---

## 7. Adding Your First Project (Local or Remote Clone)

Click **`+`** next to the project switcher in the top header to open **Create Project**.

### Option 1: Clone Remote Repo (Recommended for Containers & Clean Isolation)
1. Select **Clone Remote Repo**.
2. Paste an **HTTPS Git URL** (e.g., `https://github.com/org/repo.git`). Project Name and Project Key auto-populate automatically and can be edited freely.
3. For private repositories, expand/fill **HTTPS Username** (defaults to `x-access-token` for GitHub/GitLab PATs) and **Personal Access Token**. The PAT is encrypted with AES-256-GCM and fail-closed pinned to the repository's HTTPS host allowlist.
4. Destination defaults to `<data-dir>/repos/<project-key>` (in `team` mode, custom paths outside `<data-dir>/repos` are blocked to prevent arbitrary server writes).
5. Click **Clone & Create Project**. Cadence clones safely into a staging directory before atomic rename, auto-detects the repository's default branch, configures `allowed_hosts`, records `git_repo_clone` in the Security Audit Log, and optionally seeds the starter AI engineering team.

### Option 2: Local Directory
1. Select **Local Directory**.
2. Enter Project Name, Project Key, and the path to an existing local Git checkout (e.g., `/home/user/code/my-app`).
3. Click **Create Project**.

### Keeping Cloned Repositories Up to Date
Open **Project Settings → Git & Credentials** and click **Sync from Remote** anytime. Cadence fetches pruned refs directly from your allowlisted `repo_url` (`git fetch --prune`) and safely fast-forwards the default branch if your checkout is clean (never rewriting history or touching dirty files).

---

## Next Steps
- [Agents, Runtimes & MCP Manual](agents-and-runtimes.md) — Learn how Cadence executes CLIs, manages budgets, and exposes its 12 MCP tools.
- [Operations & Configuration Reference](operations-and-configuration.md) — Full CLI flag, environment variable, merge queue, backup, and key-rotation runbook.
- [Security Threat Model](../SECURITY_THREAT_MODEL.md) — Executable threat-to-test matrix.
