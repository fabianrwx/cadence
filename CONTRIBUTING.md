# Contributing to Cadence

Thank you for your interest in contributing to **Cadence**!

---

## Engineering Standard

Every feature or bug fix follows the **Analyze → Build → Harden → Test** quality gate documented in [AGENTS.md](AGENTS.md):

1. **Single Shared Domain Service (`internal/service`):** Keep HTTP handlers (`internal/api`), MCP tools (`internal/mcp`), CLI subcommands (`cmd/cadence`), and background workers (`internal/reconciler`, `internal/orchestrator`) as thin adapters over `internal/service`.
2. **Short Explicit SQLite Transactions:** Never hold a DB transaction open across Git operations, network requests, or agent subprocesses. Never swallow database errors.
3. **Approval ≠ Completion:** Only verified merges in `.worktrees/_integration` mark issues `done` with a recorded `merged_sha`.
4. **Light & Dark Mode UI Polish:** Test all UI changes in both themes with strict CSP compliance (no `dangerouslySetInnerHTML`, no inline scripts).

---

## Local Development Setup

### Prerequisites
- **Go 1.27+**
- **Node.js 22+** & `npm`
- **Git**
- Optional: [go-task (`task`)](https://taskfile.dev/) for convenience commands in [Taskfile.yml](Taskfile.yml)

### Build & Run
```bash
# Install frontend dependencies once
cd web && npm ci && cd ..

# Build embedded React SPA + static Go binary
task build
# (or manually: (cd web && npm run build) && CGO_ENABLED=0 go build -o bin/cadence ./cmd/cadence)

# Start local solo server (http://127.0.0.1:8080)
./bin/cadence serve --seed
```

For hot-reloading UI development, run `./bin/cadence serve` in one terminal and `cd web && npm run dev` in another.

---

## Required Verification Before Opening a PR

Run the exact CI quality gate locally before pushing:

```bash
cd web && npm run build && cd ..
go vet ./...
go test ./... -race -count=1
CGO_ENABLED=0 go build -o bin/cadence ./cmd/cadence
```

If your change affects authentication, authorization, Git URL/host validation, credential storage, subprocess isolation, or outbound webhooks, add a corresponding regression test in `internal/security/adversarial_test.go` and update [SECURITY_THREAT_MODEL.md](SECURITY_THREAT_MODEL.md).

---

## Pull Request Process

1. Fork the repository and create a focused branch off `main`.
2. Write clear commit messages describing **why** the change is needed.
3. Include unit and `-race` tests covering new behavior and edge cases.
4. For UI changes, attach before/after screenshots in both Light and Dark mode.
5. Open a Pull Request using the PR template and ensure all CI checks pass.
