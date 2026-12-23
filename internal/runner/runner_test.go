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

func TestGeminiStreamParsingResumeAndMCPSettings(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "AIza-test-key")

	// 1. Verify BuildCommand includes --model and --resume for gemini.
	bin, args, err := BuildCommand(RunRequest{
		Provider: "gemini",
		Model:    "gemini-2.5-pro",
		Prompt:   "Fix bug",
		ResumeID: "gem-sess-7",
	})
	if err != nil || bin != "gemini" {
		t.Fatalf("BuildCommand(gemini): bin=%q err=%v", bin, err)
	}
	joinedArgs := strings.Join(args, " ")
	for _, want := range []string{"-p Fix bug", "--output-format stream-json", "--yolo", "--model gemini-2.5-pro", "--resume gem-sess-7"} {
		if !strings.Contains(joinedArgs, want) {
			t.Fatalf("expected %q in gemini args %q", want, joinedArgs)
		}
	}

	// 2. Verify Gemini stream-json parsing: init, skip user echo, assistant message, cached stats.
	initEvs := ParseStreamLine("gemini", `{"type":"init","session_id":"gem-sess-1","model":"gemini-2.5-pro"}`)
	if len(initEvs) != 1 || initEvs[0].Kind != "status" || initEvs[0].SessionID != "gem-sess-1" || !strings.Contains(initEvs[0].Text, "gemini-2.5-pro") {
		t.Fatalf("unexpected gemini init event: %+v", initEvs)
	}
	if userEcho := ParseStreamLine("gemini", `{"type":"message","role":"user","content":"huge prompt echo"}`); len(userEcho) != 0 {
		t.Fatalf("expected user role message echo to be ignored, got %+v", userEcho)
	}
	asstEvs := ParseStreamLine("gemini", `{"type":"message","role":"assistant","content":"Done fixing bug."}`)
	if len(asstEvs) != 1 || asstEvs[0].Kind != "message" || asstEvs[0].Text != "Done fixing bug." {
		t.Fatalf("unexpected gemini assistant message: %+v", asstEvs)
	}
	resEvs := ParseStreamLine("gemini", `{"type":"result","session_id":"gem-sess-1","stats":{"input_tokens":2000,"output_tokens":450,"cached":1500}}`)
	if len(resEvs) != 1 || resEvs[0].Kind != "usage" || resEvs[0].TokensIn != 2000 || resEvs[0].TokensOut != 450 || resEvs[0].CacheReadTokens != 1500 {
		t.Fatalf("expected gemini cached token stats parsed, got %+v", resEvs)
	}

	// 3. End-to-end Manager.Dispatch verifies GEMINI_CLI_TRUST_WORKSPACE=true,
	//    .gemini/settings.json merge with mode 0600, and --resume on second run.
	ctx := context.Background()
	tmp := t.TempDir()
	projRoot := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(filepath.Join(projRoot, ".gemini"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Existing .mcp.json so Manager extracts CADENCE_MCP_URL & CADENCE_MCP_TOKEN.
	mcpJSON := `{"mcpServers":{"cadence":{"command":"cadence","args":["mcp","--url","http://127.0.0.1:8080/mcp","--token","tok-gem-123"]}}}`
	if err := os.WriteFile(filepath.Join(projRoot, ".mcp.json"), []byte(mcpJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	// Pre-existing .gemini/settings.json with another server & custom setting that must be preserved.
	if err := os.WriteFile(filepath.Join(projRoot, ".gemini", "settings.json"), []byte(`{"theme":"dark","mcpServers":{"other":{"url":"http://example.com"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	toolsDir := filepath.Join(tmp, "tools")
	binDir := filepath.Join(toolsDir, "node_modules", ".bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	capturePath := filepath.Join(tmp, "gemini-capture.txt")
	fakeGemini := filepath.Join(binDir, "gemini")
	script := "#!/bin/sh\nprintf 'TRUST=%s ARGS=%s\\n' \"$GEMINI_CLI_TRUST_WORKSPACE\" \"$*\" >> " + capturePath + "\necho '{\"type\":\"init\",\"session_id\":\"gem-live-99\",\"model\":\"gemini-2.5-pro\"}'\necho '{\"type\":\"result\",\"session_id\":\"gem-live-99\",\"stats\":{\"input_tokens\":100,\"output_tokens\":25,\"cached\":80}}'\n"
	if err := os.WriteFile(fakeGemini, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(ctx, filepath.Join(tmp, "cadence.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	key, _ := secret.DeriveKey("gemini-test")
	bus := events.NewBus()
	svc := service.New(st, bus, key)
	u, _ := svc.EnsureLocalUser(ctx)

	proj, err := svc.CreateProject(ctx, service.CreateProjectInput{Key: "GEM", Name: "Gemini Test", RootDir: projRoot})
	if err != nil {
		t.Fatal(err)
	}
	ag, err := st.CreateAgent(ctx, store.Agent{
		ID:         uuid.NewString(),
		ProjectID:  proj.ID,
		Name:       "Gemini Dev",
		Handle:     "gemini-dev",
		Provider:   "gemini",
		CLICommand: "gemini",
		Model:      "gemini-2.5-pro",
		Role:       domain.RoleDeveloper,
		Enabled:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	iss, err := svc.CreateIssue(ctx, proj.Key, u.ID, service.CreateIssueInput{
		Title:           "Test Gemini MCP and Resume",
		Status:          domain.StatusTodo,
		AssignedAgentID: ag.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(st, bus, NewLocalExecRunner())
	mgr.SetToolsDir(toolsDir)
	ch, unsub := bus.Subscribe(proj.ID)
	defer unsub()

	waitFinish := func(runID string) {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for {
			select {
			case ev := <-ch:
				if ev.Type == "run.finished" && ev.EntityID == runID {
					return
				}
			case <-deadline:
				t.Fatalf("timed out waiting for run %s", runID)
			}
		}
	}

	run1, err := mgr.Dispatch(ctx, DispatchInput{ProjectKey: proj.Key, IssueKey: iss.Key, Kind: "implement", Prompt: "First run"})
	if err != nil {
		t.Fatalf("Dispatch 1: %v", err)
	}
	waitFinish(run1.ID)

	// Verify .gemini/settings.json has mode 0600, preserved existing settings, and wired cadence MCP.
	settingsPath := filepath.Join(projRoot, ".gemini", "settings.json")
	info, err := os.Stat(settingsPath)
	if err != nil {
		t.Fatalf("stat .gemini/settings.json: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected 0600 perms on .gemini/settings.json, got %o", perm)
	}
	rawSettings, _ := os.ReadFile(settingsPath)
	sStr := string(rawSettings)
	for _, want := range []string{`"theme": "dark"`, `"other"`, `"http://127.0.0.1:8080/mcp"`, `"Bearer tok-gem-123"`, `"trust": true`} {
		if !strings.Contains(sStr, want) {
			t.Fatalf("expected %q in .gemini/settings.json, got:\n%s", want, sStr)
		}
	}

	// Second dispatch with ResumeLast: true must pass --resume gem-live-99.
	run2, err := mgr.Dispatch(ctx, DispatchInput{ProjectKey: proj.Key, IssueKey: iss.Key, Kind: "directive", Prompt: "Add another test", ResumeLast: true})
	if err != nil {
		t.Fatalf("Dispatch 2: %v", err)
	}
	waitFinish(run2.ID)

	captured, err := os.ReadFile(capturePath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(captured)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 captured invocations, got %d: %s", len(lines), string(captured))
	}
	if !strings.Contains(lines[0], "TRUST=true") {
		t.Fatalf("expected GEMINI_CLI_TRUST_WORKSPACE=true on run 1, got: %s", lines[0])
	}
	if !strings.Contains(lines[1], "--resume gem-live-99") {
		t.Fatalf("expected --resume gem-live-99 on run 2, got: %s", lines[1])
	}

	// Verify PrepareRunEnv writes an isolated Cadence-only MCP config (excluding foreign servers)
	// and injects default per-agent Git author/committer identity for container commits.
	_ = os.WriteFile(filepath.Join(projRoot, ".mcp.json"), []byte(`{"mcpServers":{"shepherd":{"command":"shepherd-mcp"},"cadence":{"command":"cadence","args":["mcp","--url","http://127.0.0.1:8080/mcp","--token","tok-gem-123"]}}}`), 0o600)
	isolatedMCP, _, _, prepEnv := mgr.PrepareRunEnv(ctx, proj, ag, projRoot, "http://127.0.0.1:8080")
	if isolatedMCP == "" || isolatedMCP == filepath.Join(projRoot, ".mcp.json") {
		t.Fatalf("expected isolated MCP config outside repo, got %q", isolatedMCP)
	}
	isoRaw, err := os.ReadFile(isolatedMCP)
	if err != nil {
		t.Fatalf("read isolated MCP config: %v", err)
	}
	if !strings.Contains(string(isoRaw), `"cadence"`) || strings.Contains(string(isoRaw), `"shepherd"`) {
		t.Fatalf("expected Cadence-only isolated MCP config without shepherd, got: %s", string(isoRaw))
	}
	_, claudeArgs, err := BuildCommand(RunRequest{Provider: "claude", Prompt: "hi", MCPConfigPath: isolatedMCP})
	if err != nil || !strings.Contains(strings.Join(claudeArgs, " "), "--strict-mcp-config --mcp-config "+isolatedMCP) {
		t.Fatalf("expected --strict-mcp-config for claude, got %v err=%v", claudeArgs, err)
	}
	_, gemMCPArgs, err := BuildCommand(RunRequest{Provider: "gemini", Prompt: "hi", MCPConfigPath: isolatedMCP})
	if err != nil || !strings.Contains(strings.Join(gemMCPArgs, " "), "--allowed-mcp-server-names cadence") {
		t.Fatalf("expected --allowed-mcp-server-names cadence for gemini, got %v err=%v", gemMCPArgs, err)
	}
	envJoined := strings.Join(prepEnv, "\n")
	for _, want := range []string{
		"GIT_AUTHOR_NAME=Gemini Dev",
		"GIT_AUTHOR_EMAIL=gemini-dev@cadence.local",
		"GIT_COMMITTER_NAME=Cadence",
		"GIT_COMMITTER_EMAIL=cadence@cadence.local",
		"GEMINI_CLI_TRUST_WORKSPACE=true",
	} {
		if !strings.Contains(envJoined, want) {
			t.Fatalf("expected %q in PrepareRunEnv output, got:\n%s", want, envJoined)
		}
	}
}
