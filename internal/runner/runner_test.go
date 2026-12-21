package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/fabianrwx/cadence/internal/domain"
	"github.com/fabianrwx/cadence/internal/events"
	"github.com/fabianrwx/cadence/internal/secret"
	"github.com/fabianrwx/cadence/internal/service"
	"github.com/fabianrwx/cadence/internal/store"
)

func TestScrubbedEnvBlocksDaemonSecrets(t *testing.T) {
	t.Setenv("CADENCE_CREDENTIAL_KEY", "super-secret-daemon-key")
	t.Setenv("SESSION_SECRET", "super-secret-session")
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-allowed")

	env := ScrubbedEnv("CADENCE_RUN_ID=run-123")
	joined := strings.Join(env, "\n")
	if strings.Contains(joined, "super-secret-daemon-key") || strings.Contains(joined, "super-secret-session") {
		t.Fatalf("daemon secret leaked into scrubbed agent env: %s", joined)
	}
	if !strings.Contains(joined, "ANTHROPIC_API_KEY=sk-ant-allowed") {
		t.Fatalf("expected provider key preserved in env")
	}
}

func TestParseClaudeStreamJSONAndManagerBudgetBreaker(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// Verify Claude NDJSON parser extracts session_id, tool_call, usage, and cost_usd.
	evs := ParseStreamLine("claude", `{"type":"assistant","session_id":"sess-42","message":{"usage":{"input_tokens":1200,"output_tokens":350},"content":[{"type":"tool_use","name":"Edit","input":{"file":"main.go"}},{"type":"text","text":"Implemented fix."}]}}`)
	if len(evs) < 3 {
		t.Fatalf("expected usage+tool_call+message events, got %+v", evs)
	}
	resEvs := ParseStreamLine("claude", `{"type":"result","session_id":"sess-42","total_cost_usd":0.42,"result":"All tests pass."}`)
	if len(resEvs) != 2 || resEvs[0].CostUSD != 0.42 {
		t.Fatalf("expected cost 0.42 + result message, got %+v", resEvs)
	}

	// Verify Agy step_update NDJSON parser extracts conversation_id, real token usage, and tool_call.
	agyUsage := ParseStreamLine("agy", `{"event":"step_update","step_update":{"conversation_id":"conv-99","state":"DONE","step_type":"agent_response","usage":{"input_tokens":3777,"output_tokens":16816,"cache_read_tokens":18958}}}`)
	if len(agyUsage) < 1 || agyUsage[0].SessionID != "conv-99" || agyUsage[0].TokensIn != 3777 || agyUsage[0].TokensOut != 16816 || agyUsage[0].CacheReadTokens != 18958 {
		t.Fatalf("expected Agy usage+session parsed, got %+v", agyUsage)
	}
	agyTool := ParseStreamLine("agy", `{"event":"step_update","step_update":{"conversation_id":"conv-99","state":"ACTIVE","step_type":"tool","tool_name":"write_file","tool_info":{"parameters":{"Path":"dashboard.html"}}}}`)
	if len(agyTool) != 1 || agyTool[0].Kind != "tool_call" || agyTool[0].ToolName != "write_file" {
		t.Fatalf("expected Agy tool_call parsed, got %+v", agyTool)
	}

	// End-to-end real OS subprocess run using a tiny shell script emitting stream-json.
	tmp := t.TempDir()
	scriptPath := filepath.Join(tmp, "mock-claude.sh")
	script := `#!/bin/sh
echo '{"type":"system","subtype":"init","session_id":"sess-real-1"}'
echo '{"type":"assistant","session_id":"sess-real-1","message":{"usage":{"input_tokens":500,"output_tokens":200},"content":[{"type":"tool_use","name":"Bash","input":{"cmd":"go test ./..."}},{"type":"text","text":"Tests green."}]}}'
echo '{"type":"result","session_id":"sess-real-1","total_cost_usd":0.35,"result":"Completed implementation and tests."}'
`
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(ctx, filepath.Join(tmp, "cadence.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	key, _ := secret.DeriveKey("runner-test")
	bus := events.NewBus()
	svc := service.New(st, bus, key)
	u, _ := svc.EnsureLocalUser(ctx)

	proj, err := svc.CreateProject(ctx, service.CreateProjectInput{
		Key:            "RUN",
		Name:           "Runner Test",
		BudgetLimitUSD: 10.0,
	})
	if err != nil {
		t.Fatal(err)
	}
	ag, err := svc.CreateAgent(ctx, proj.Key, service.CreateAgentInput{
		Name:       "Mock Claude",
		Handle:     "mock-claude",
		Provider:   "custom",
		CLICommand: scriptPath,
		Role:       domain.RoleDeveloper,
	})
	if err != nil {
		t.Fatal(err)
	}
	iss, err := svc.CreateIssue(ctx, proj.Key, u.ID, service.CreateIssueInput{
		Title:           "Run structured stream test",
		Status:          domain.StatusTodo,
		AssignedAgentID: ag.ID,
		BudgetUSD:       5.0,
	})
	if err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(st, bus, NewLocalExecRunner())
	ch, unsub := bus.Subscribe(proj.ID)
	defer unsub()

	runRec, err := mgr.Dispatch(ctx, DispatchInput{
		ProjectKey: proj.Key,
		IssueKey:   iss.Key,
		Kind:       "implement",
	})
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}

	// Wait for run.finished SSE event.
	deadline := time.After(5 * time.Second)
	finished := false
	for !finished {
		select {
		case ev := <-ch:
			if ev.Type == "run.finished" && ev.EntityID == runRec.ID {
				finished = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for run.finished")
		}
	}

	// Verify real tokens, real USD cost, session ID, run events, and agent summary comment!
	updatedIss, err := st.GetIssue(ctx, proj.ID, iss.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updatedIss.CostUSD < 0.34 || updatedIss.TokensIn != 500 || updatedIss.TokensOut != 200 {
		t.Fatalf("expected rolled-up real cost/tokens on issue, got cost=%v in=%d out=%d", updatedIss.CostUSD, updatedIss.TokensIn, updatedIss.TokensOut)
	}
	runEvs, err := st.ListRunEvents(ctx, runRec.ID)
	if err != nil || len(runEvs) < 3 {
		t.Fatalf("expected persisted run_events, got %d err=%v", len(runEvs), err)
	}
	comments, err := st.ListComments(ctx, iss.ID)
	if err != nil || len(comments) == 0 || comments[0].AuthorKind != "agent" {
		t.Fatalf("expected agent summary comment on issue, got %+v", comments)
	}
}

func TestManagerScopedVaultKeyInjectionAndToolsBinDir(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "")

	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "cadence.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	bus := events.NewBus()
	key, err := secret.DeriveKey("vault-scope-test")
	if err != nil {
		t.Fatal(err)
	}
	svc := service.New(st, bus, key)
	u, err := svc.EnsureLocalUser(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetProviderKey(ctx, u, "ANTHROPIC_API_KEY", "sk-ant-vault-only"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetProviderKey(ctx, u, "OPENAI_API_KEY", "sk-openai-must-not-leak"); err != nil {
		t.Fatal(err)
	}

	// Put a fake "claude" binary ONLY inside managed toolsDir (not on parent PATH).
	toolsDir := filepath.Join(t.TempDir(), "tools")
	binDir := filepath.Join(toolsDir, "node_modules", ".bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	outFile := filepath.Join(t.TempDir(), "captured.txt")
	fakeClaude := filepath.Join(binDir, "claude")
	script := "#!/bin/sh\nprintf 'ANT=%s\nOAI=%s\n' \"$ANTHROPIC_API_KEY\" \"$OPENAI_API_KEY\" > " + outFile + "\necho '{\"type\":\"result\",\"result\":\"ok\"}'\n"
	if err := os.WriteFile(fakeClaude, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	proj, err := svc.CreateProject(ctx, service.CreateProjectInput{Key: "VLT", Name: "Vault Test"})
	if err != nil {
		t.Fatal(err)
	}
	ag, err := st.CreateAgent(ctx, store.Agent{
		ID:         uuid.NewString(),
		ProjectID:  proj.ID,
		Name:       "Claude Bot",
		Handle:     "claude-bot",
		Provider:   "claude",
		CLICommand: "claude",
		Role:       domain.RoleDeveloper,
		Enabled:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	iss, err := svc.CreateIssue(ctx, proj.Key, u.ID, service.CreateIssueInput{
		Title:           "Verify scoped vault key",
		Status:          domain.StatusTodo,
		AssignedAgentID: ag.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(st, bus, NewLocalExecRunner())
	mgr.SetToolsDir(toolsDir)
	mgr.SetEncryptionKey(key)

	ch, unsub := bus.Subscribe(proj.ID)
	defer unsub()

	runRec, err := mgr.Dispatch(ctx, DispatchInput{ProjectKey: proj.Key, IssueKey: iss.Key, Kind: "implement"})
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev := <-ch:
			if ev.Type == "run.finished" && ev.EntityID == runRec.ID {
				raw, readErr := os.ReadFile(outFile)
				if readErr != nil {
					t.Fatalf("expected managed claude binary to execute: %v", readErr)
				}
				got := string(raw)
				if !strings.Contains(got, "ANT=sk-ant-vault-only") {
					t.Fatalf("expected ANTHROPIC_API_KEY injected into claude run, got %q", got)
				}
				if strings.Contains(got, "sk-openai-must-not-leak") {
					t.Fatalf("CRITICAL: OPENAI_API_KEY leaked into claude run: %q", got)
				}
				return
			}
		case <-deadline:
			t.Fatal("timed out waiting for managed claude run to finish")
		}
	}
}

func TestParseStreamLinePiJSONEvents(t *testing.T) {
	t.Parallel()
	startEvs := ParseStreamLine("pi", `{"type":"tool_execution_start","toolName":"bash","args":{"command":"go test ./..."}}`)
	if len(startEvs) != 1 || startEvs[0].Kind != "tool_call" || startEvs[0].ToolName != "bash" {
		t.Fatalf("unexpected Pi tool_execution_start: %+v", startEvs)
	}
	endEvs := ParseStreamLine("pi", `{"type":"tool_execution_end","toolName":"bash","result":"PASS","isError":false}`)
	if len(endEvs) != 1 || endEvs[0].Kind != "tool_result" || endEvs[0].Text != "PASS" {
		t.Fatalf("unexpected Pi tool_execution_end: %+v", endEvs)
	}
	msgEvs := ParseStreamLine("pi", `{"type":"message_end","message":{"role":"assistant","content":[{"type":"thinking","thinking":"Checking tests"},{"type":"text","text":"All tests passed."}],"usage":{"input":1200,"output":350,"cacheRead":800,"cost":{"total":0.042}}}}`)
	if len(msgEvs) != 3 {
		t.Fatalf("expected usage + thought + message from Pi message_end, got %+v", msgEvs)
	}
	if msgEvs[0].Kind != "usage" || msgEvs[0].TokensIn != 1200 || msgEvs[0].TokensOut != 350 || msgEvs[0].CacheReadTokens != 800 || msgEvs[0].CostUSD < 0.041 {
		t.Fatalf("unexpected Pi usage event: %+v", msgEvs[0])
	}
}
