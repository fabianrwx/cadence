# AGENTS.md — Cadence Operating Manual

> Single source of truth for humans and autonomous agents working on **Cadence** — an Enterprise Jira-style Agentic Software Factory.

---

## 0. Mandatory Engineering Gate: Analyze → Build → Harden → Test

Every feature or change MUST pass all four stages before being considered done:

1. **Analyze (Impact & Value Gate):** Confirm the feature solves a real user or agent workflow problem, uses real data sources (never regex guesswork or mock fallbacks), and will be wired end-to-end across storage, service, API/MCP, events, and UI. Cut low-impact or theatrical ideas early.
2. **Build (Complete Vertical Slice):** Implement cleanly through `domain → store → service → api/mcp → events → web`. Never leave dead tables, dead columns, or swallowed DB errors (`_ = store.Write(...)` is forbidden).
3. **Harden (Security, Concurrency & Polish):** Verify CAS state transitions, short explicit DB transactions (never hold a transaction across Git, network, or subprocess I/O), auth/CSRF/strict CSP, `Setpgid` process cleanup, and both Light & Dark UI polish.
4. **Test (Automated Proof):** Ship unit tests, `-race` concurrency tests, API/MCP parity checks, and adversarial security regression tests. Always finish with `go vet ./...`, `go test ./... -race -count=1`, and `CGO_ENABLED=0 go build ./...`.

---

## 1. Architecture Invariants

- **Single Shared Domain Service (`internal/service`):** HTTP handlers (`internal/api`), MCP tools (`internal/mcp`), CLI subcommands (`cmd/cadence`), and background reconcilers (`internal/reconciler`) are thin adapters over `internal/service`. Never duplicate business logic across transports.
- **No Per-Request DB Transactions:** SQLite runs in WAL mode with short, explicit transactions around state mutations only. Never hold a DB transaction open across Git commands, HTTP requests, or agent subprocesses.
- **Approval ≠ Completion:** QA approval transitions an issue to `approved` (and enqueues merge if autonomy permits). Only the merge worker marks an issue `done` after recording a verified `merged_sha`.
- **Dedicated Integration Worktree:** Never mutate the user's primary checkout during merges or tests. Use `.worktrees/_integration`.
- **Single Static Binary:** The React + TypeScript + Vite + Tailwind SPA (`web/`) compiles to `web/dist/` and embeds directly into the Go binary via `//go:embed`.
- **No Herdr Dependency:** Agents execute directly inside isolated worktrees via structured headless CLI/SDK runners (`internal/runner`) with real exit codes, heartbeats, and real token/USD telemetry.
