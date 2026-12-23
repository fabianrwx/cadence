package orchestrator

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/fabianrwx/cadence/internal/domain"
	"github.com/fabianrwx/cadence/internal/events"
	"github.com/fabianrwx/cadence/internal/runner"
	"github.com/fabianrwx/cadence/internal/secret"
	"github.com/fabianrwx/cadence/internal/service"
	"github.com/fabianrwx/cadence/internal/store"
)

func TestArchitectChatStreamingResumeAndClear(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "AIza-arch-test")
	ctx := context.Background()
	tmp := t.TempDir()

	// Create a fake gemini CLI emitting init, tool_use, delta message chunks, and result stats.
	toolsDir := filepath.Join(tmp, "tools")
	binDir := filepath.Join(toolsDir, "node_modules", ".bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	argsLog := filepath.Join(tmp, "args.log")
	fakeGemini := filepath.Join(binDir, "gemini")
	script := `#!/bin/sh
echo "ARGS:$*" >> ` + argsLog + `
echo '{"type":"init","session_id":"arch-sess-77","model":"gemini-2.5-pro"}'
echo '{"type":"tool_use","tool_name":"read_file","parameters":{"path":"requirements.md"}}'
echo '{"type":"message","role":"assistant","content":"Here is the ","delta":true}'
echo '{"type":"message","role":"assistant","content":"architecture plan.","delta":true}'
echo '{"type":"result","session_id":"arch-sess-77","stats":{"input_tokens":1200,"output_tokens":300,"cached":600}}'
`
	if err := os.WriteFile(fakeGemini, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(ctx, filepath.Join(tmp, "cadence.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	key, _ := secret.DeriveKey("arch-test")
	bus := events.NewBus()
	svc := service.New(st, bus, key)

	proj, err := svc.CreateProject(ctx, service.CreateProjectInput{
		Key:     "ARC",
		Name:    "Architect Test",
		RootDir: tmp,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.CreateAgent(ctx, store.Agent{
		ID:         uuid.NewString(),
		ProjectID:  proj.ID,
		Name:       "Aria (Lead)",
		Handle:     "aria-lead",
		Provider:   "gemini",
		Model:      "gemini-2.5-pro",
		CLICommand: "gemini",
		Role:       domain.RoleLead,
		Enabled:    true,
	})
	if err != nil {
		t.Fatal(err)
	}

	runMgr := runner.NewManager(st, bus, runner.NewLocalExecRunner())
	runMgr.SetToolsDir(toolsDir)
	orch := New(st, bus, runMgr, runner.NewLocalExecRunner(), "http://127.0.0.1:8080")

	ch, unsub := bus.Subscribe(proj.ID)
	defer unsub()

	waitFinished := func() {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for {
			select {
			case ev := <-ch:
				if ev.Type == "architect.finished" {
					return
				}
			case <-deadline:
				t.Fatal("timed out waiting for architect.finished")
			}
		}
	}

	// Turn 1: persists user message, accumulates Gemini delta chunks, tool calls, session_id, and tokens.
	if _, err := orch.SendArchitectMessage(ctx, proj.Key, "Alice", "Read requirements.md"); err != nil {
		t.Fatalf("SendArchitectMessage turn 1: %v", err)
	}
	waitFinished()

	state, err := orch.GetArchitectState(ctx, proj.Key)
	if err != nil {
		t.Fatal(err)
	}
	if state.Active || len(state.Messages) != 2 {
		t.Fatalf("expected 2 persisted messages after turn 1, got active=%v count=%d", state.Active, len(state.Messages))
	}
	reply := state.Messages[1]
	if reply.Role != "assistant" || reply.Content != "Here is the architecture plan." {
		t.Fatalf("expected concatenated delta reply, got %q", reply.Content)
	}
	if reply.CLISessionID != "arch-sess-77" || reply.TokensIn != 1200 || reply.TokensOut != 300 || reply.CacheReadTokens != 600 {
		t.Fatalf("unexpected reply telemetry: %+v", reply)
	}
	if len(reply.ToolCalls) != 1 || reply.ToolCalls[0].Name != "read_file" {
		t.Fatalf("expected recorded tool call, got %+v", reply.ToolCalls)
	}

	// Turn 2: automatically passes --resume arch-sess-77.
	if _, err := orch.SendArchitectMessage(ctx, proj.Key, "Alice", "Create the epic now"); err != nil {
		t.Fatalf("SendArchitectMessage turn 2: %v", err)
	}
	waitFinished()

	rawArgs, _ := os.ReadFile(argsLog)
	if !strings.Contains(string(rawArgs), "--resume arch-sess-77") {
		t.Fatalf("expected --resume arch-sess-77 on turn 2, got:\n%s", string(rawArgs))
	}

	// Clear resets thread cleanly.
	if err := orch.ClearArchitectThread(ctx, proj.Key); err != nil {
		t.Fatalf("ClearArchitectThread: %v", err)
	}
	state2, err := orch.GetArchitectState(ctx, proj.Key)
	if err != nil || len(state2.Messages) != 0 {
		t.Fatalf("expected empty thread after clear, got %d err=%v", len(state2.Messages), err)
	}
}

func TestEpicDecomposeLiveStreamAndCancel(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	// Slow mock CLI that emits a tool_call then sleeps so we can verify live streaming + CancelEpicDecompose.
	scriptPath := filepath.Join(tmp, "slow-lead.sh")
	script := `#!/bin/sh
echo '{"type":"init","session_id":"dec-1","model":"test-model"}'
echo '{"type":"tool_use","tool_name":"cadence_create_issue","parameters":{"title":"Story 1"}}'
sleep 10
`
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(ctx, filepath.Join(tmp, "cadence.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	key, _ := secret.DeriveKey("dec-test")
	bus := events.NewBus()
	svc := service.New(st, bus, key)

	proj, err := svc.CreateProject(ctx, service.CreateProjectInput{Key: "DEC", Name: "Decomp Test", RootDir: tmp})
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.CreateAgent(ctx, store.Agent{
		ID:         uuid.NewString(),
		ProjectID:  proj.ID,
		Name:       "Slow Lead",
		Handle:     "slow-lead",
		Provider:   "custom",
		CLICommand: scriptPath,
		Role:       domain.RoleLead,
		Enabled:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	ep, err := svc.CreateEpic(ctx, proj.Key, "", service.CreateEpicInput{Title: "Big Epic", Description: "From requirements.md"})
	if err != nil {
		t.Fatal(err)
	}

	runMgr := runner.NewManager(st, bus, runner.NewLocalExecRunner())
	orch := New(st, bus, runMgr, runner.NewLocalExecRunner(), "http://127.0.0.1:8080")

	ch, unsub := bus.Subscribe(proj.ID)
	defer unsub()

	if _, err := orch.DecomposeEpic(ctx, proj.Key, ep.ID); err != nil {
		t.Fatalf("DecomposeEpic: %v", err)
	}

	// Wait until at least one epic.decompose.event arrives, then verify ListEpicDecomposeRuns & cancel.
	deadline := time.After(5 * time.Second)
	sawEvent := false
	for !sawEvent {
		select {
		case ev := <-ch:
			if ev.Type == "epic.decompose.event" {
				sawEvent = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for epic.decompose.event")
		}
	}

	runs := orch.ListEpicDecomposeRuns(proj.ID)
	if len(runs) != 1 || runs[0].Status != "running" || len(runs[0].Events) == 0 {
		t.Fatalf("expected 1 running decompose snapshot with live events, got %+v", runs)
	}

	if err := orch.CancelEpicDecompose(ep.ID); err != nil {
		t.Fatalf("CancelEpicDecompose: %v", err)
	}

	// Wait for epic.decompose.finished with canceled status.
	deadline2 := time.After(5 * time.Second)
	for {
		select {
		case ev := <-ch:
			if ev.Type == "epic.decompose.finished" {
				runsAfter := orch.ListEpicDecomposeRuns(proj.ID)
				if len(runsAfter) != 1 || runsAfter[0].Status != "canceled" {
					t.Fatalf("expected canceled decompose run, got %+v", runsAfter)
				}
				// Canceling again returns error (no active run).
				if err := orch.CancelEpicDecompose(ep.ID); err == nil {
					t.Fatal("expected error canceling already-finished decomposition")
				}
				return
			}
		case <-deadline2:
			t.Fatal("timed out waiting for canceled epic.decompose.finished")
		}
	}
}

func TestArchitectChatConcurrentConflict(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	scriptPath := filepath.Join(tmp, "sleep-arch.sh")
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\nsleep 5\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(ctx, filepath.Join(tmp, "cadence.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	key, _ := secret.DeriveKey("arch-conflict")
	bus := events.NewBus()
	svc := service.New(st, bus, key)

	proj, err := svc.CreateProject(ctx, service.CreateProjectInput{Key: "CNF", Name: "Conflict", RootDir: tmp})
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.CreateAgent(ctx, store.Agent{
		ID:         uuid.NewString(),
		ProjectID:  proj.ID,
		Name:       "Lead",
		Handle:     "lead",
		Provider:   "custom",
		CLICommand: scriptPath,
		Role:       domain.RoleLead,
		Enabled:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	orch := New(st, bus, runner.NewManager(st, bus, runner.NewLocalExecRunner()), runner.NewLocalExecRunner(), "http://127.0.0.1:8080")

	if _, err := orch.SendArchitectMessage(ctx, proj.Key, "Alice", "First"); err != nil {
		t.Fatalf("first message failed: %v", err)
	}
	defer func() { _ = orch.CancelArchitectTurn(ctx, proj.Key) }()

	if _, err := orch.SendArchitectMessage(ctx, proj.Key, "Alice", "Second"); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("expected ErrConflict on concurrent turn, got %v", err)
	}
}

func TestArchitectChatDeduplicatesClaudeAssistantAndResultMessages(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	// Claude Code emits the same final response in both `assistant` and `result`.
	scriptPath := filepath.Join(tmp, "mock-claude.sh")
	script := `#!/bin/sh
echo '{"type":"system","subtype":"init","session_id":"cl-dup-1"}'
echo '{"type":"assistant","session_id":"cl-dup-1","message":{"content":[{"type":"text","text":"Created epic and 3 stories."}]}}'
echo '{"type":"result","session_id":"cl-dup-1","total_cost_usd":0.02,"result":"Created epic and 3 stories."}'
`
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(ctx, filepath.Join(tmp, "cadence.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	key, _ := secret.DeriveKey("claude-dedup")
	bus := events.NewBus()
	svc := service.New(st, bus, key)
	proj, err := svc.CreateProject(ctx, service.CreateProjectInput{Key: "DUP", Name: "Dedup", RootDir: tmp})
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.CreateAgent(ctx, store.Agent{
		ID:         uuid.NewString(),
		ProjectID:  proj.ID,
		Name:       "Aria",
		Handle:     "aria-lead",
		Provider:   "custom",
		CLICommand: scriptPath,
		Role:       domain.RoleLead,
		Enabled:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	orch := New(st, bus, runner.NewManager(st, bus, runner.NewLocalExecRunner()), runner.NewLocalExecRunner(), "http://127.0.0.1:8080")
	ch, unsub := bus.Subscribe(proj.ID)
	defer unsub()

	if _, err := orch.SendArchitectMessage(ctx, proj.Key, "Bob", "Create stories"); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev := <-ch:
			if ev.Type == "architect.finished" {
				state, err := orch.GetArchitectState(ctx, proj.Key)
				if err != nil || len(state.Messages) != 2 {
					t.Fatalf("expected 2 messages, got %d err=%v", len(state.Messages), err)
				}
				if got := state.Messages[1].Content; got != "Created epic and 3 stories." {
					t.Fatalf("expected deduplicated reply, got %q", got)
				}
				return
			}
		case <-deadline:
			t.Fatal("timed out waiting for architect.finished")
		}
	}
}
