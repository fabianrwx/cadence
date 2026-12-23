// Package runner executes AI coding agents directly in isolated Git worktrees
// using native structured JSON-streaming CLI modes (Claude Code, Gemini CLI,
// Codex CLI, or custom commands) — completely eliminating Herdr TUI scraping.
package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// RunRequest describes one structured agent invocation inside a worktree.
type RunRequest struct {
	RunID         string
	ProjectID     string
	ProjectKey    string
	IssueID       string
	IssueKey      string
	AgentID       string
	AgentHandle   string
	Provider      string // "claude" | "agy" | "gemini" | "codex" | "custom"
	Model         string
	CLICommand    string
	WorkDir       string
	Prompt        string
	ResumeID      string
	MCPConfigPath string
	ToolsBinDir   string
	ExtraBinDirs  []string
	ExtraEnv      []string
	Timeout       time.Duration
}

// StreamEvent is a single normalized event parsed from an agent's JSON stream.
type StreamEvent struct {
	Kind            string         `json:"kind"` // "thought" | "tool_call" | "tool_result" | "message" | "command" | "usage" | "status" | "error"
	Text            string         `json:"text,omitempty"`
	Delta           bool           `json:"delta,omitempty"`
	ToolName        string         `json:"tool_name,omitempty"`
	ToolInput       string         `json:"tool_input,omitempty"`
	SessionID       string         `json:"session_id,omitempty"`
	TokensIn        int64          `json:"tokens_in,omitempty"`
	TokensOut       int64          `json:"tokens_out,omitempty"`
	CacheReadTokens int64          `json:"cache_read_tokens,omitempty"`
	CostUSD         float64        `json:"cost_usd,omitempty"`
	Raw             map[string]any `json:"raw,omitempty"`
}

// RunResult is the terminal outcome of an agent process.
type RunResult struct {
	ExitCode        int
	SessionID       string
	TokensIn        int64
	TokensOut       int64
	CacheReadTokens int64
	CostUSD         float64
	LastMessage     string
	ErrorSummary    string
	Canceled        bool
	TimedOut        bool
}

// RunHandle controls a live subprocess-backed agent run.
type RunHandle interface {
	Events() <-chan StreamEvent
	Wait() RunResult
	Cancel() error
}

// Runner spawns a provider-specific agent subprocess.
type Runner interface {
	Start(ctx context.Context, req RunRequest) (RunHandle, error)
}

// ScrubbedEnv constructs a safe child environment for agent runs: it passes
// PATH, HOME, TERM, and explicit LLM provider keys while strictly stripping
// Cadence daemon secrets (CADENCE_CREDENTIAL_KEY, SESSION_SECRET, etc.).
func ScrubbedEnv(extra ...string) []string {
	allowedPrefixes := []string{
		"PATH=", "HOME=", "USER=", "SHELL=", "LANG=", "LC_", "TMPDIR=", "XDG_",
		"GOPATH=", "GOCACHE=", "GOMODCACHE=", "GOROOT=",
		"MISE_", "CARGO_", "RUSTUP_", "UV_", "NPM_CONFIG_", "npm_config_", "NODE_",
		"GIT_AUTHOR_", "GIT_COMMITTER_",
		"ANTHROPIC_", "CLAUDE_", "GEMINI_", "GOOGLE_", "AGY_", "OPENAI_", "CODEX_",
		"HTTPS_PROXY=", "HTTP_PROXY=", "NO_PROXY=", "SSL_CERT_",
	}
	blockedExact := map[string]bool{
		"CADENCE_CREDENTIAL_KEY": true,
		"SHEPHERD_CREDENTIAL_KEY": true,
		"SESSION_SECRET": true,
	}

	out := []string{"TERM=dumb", "CI=1"}
	overrides := make(map[string]bool, len(extra))
	for _, kv := range extra {
		if k, _, ok := strings.Cut(kv, "="); ok {
			overrides[k] = true
		}
	}
	for _, kv := range os.Environ() {
		k, _, ok := strings.Cut(kv, "=")
		if !ok || blockedExact[k] || overrides[k] {
			continue
		}
		for _, p := range allowedPrefixes {
			if strings.HasPrefix(kv, p) {
				out = append(out, kv)
				break
			}
		}
	}
	return append(out, extra...)
}

// ProviderEnvVars returns the allowlisted LLM API key env vars applicable to a
// given agent provider (least-privilege scoping).
func ProviderEnvVars(provider string) []string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "claude":
		return []string{"ANTHROPIC_API_KEY"}
	case "gemini":
		return []string{"GEMINI_API_KEY"}
	case "codex":
		return []string{"OPENAI_API_KEY"}
	case "pi":
		return []string{"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "GEMINI_API_KEY"}
	case "agy":
		return []string{"GEMINI_API_KEY"}
	default:
		return nil
	}
}

// BuildCommand builds the provider-specific headless streaming CLI command.
func BuildCommand(req RunRequest) (string, []string, error) {
	bin := strings.TrimSpace(req.CLICommand)
	provider := strings.ToLower(strings.TrimSpace(req.Provider))
	if bin == "" {
		switch provider {
		case "claude":
			bin = "claude"
		case "agy":
			bin = "agy"
		case "gemini":
			bin = "gemini"
		case "codex":
			bin = "codex"
		case "pi":
			bin = "pi"
		default:
			return "", nil, errors.New("runner: cli_command is required for custom provider")
		}
	}

	switch provider {
	case "claude":
		args := []string{"-p", req.Prompt, "--output-format", "stream-json", "--verbose", "--dangerously-skip-permissions"}
		if req.Model != "" {
			args = append(args, "--model", req.Model)
		}
		if req.ResumeID != "" {
			args = append(args, "--resume", req.ResumeID)
		}
		if req.MCPConfigPath != "" {
			args = append(args, "--strict-mcp-config", "--mcp-config", req.MCPConfigPath)
		}
		return bin, args, nil

	case "agy":
		args := []string{"-p", req.Prompt, "--output-format", "stream-json", "--dangerously-skip-permissions"}
		if req.Model != "" {
			args = append(args, "--model", req.Model)
		}
		if req.ResumeID != "" {
			args = append(args, "--resume", req.ResumeID)
		}
		return bin, args, nil

	case "gemini":
		args := []string{"-p", req.Prompt, "--output-format", "stream-json", "--yolo"}
		if req.Model != "" {
			args = append(args, "--model", req.Model)
		}
		if req.ResumeID != "" {
			args = append(args, "--resume", req.ResumeID)
		}
		if req.MCPConfigPath != "" {
			args = append(args, "--allowed-mcp-server-names", "cadence")
		}
		return bin, args, nil

	case "codex":
		args := []string{"exec", "--json", "--full-auto"}
		if req.Model != "" {
			args = append(args, "--model", req.Model)
		}
		args = append(args, req.Prompt)
		return bin, args, nil

	case "pi":
		args := []string{"-p", "--mode", "json"}
		if req.Model != "" {
			args = append(args, "--model", req.Model)
		}
		args = append(args, req.Prompt)
		return bin, args, nil

	default:
		// Custom CLI: supports splitting space-separated binary+flags, appending prompt as final arg.
		parts := strings.Fields(bin)
		if len(parts) == 0 {
			return "", nil, errors.New("runner: empty cli_command")
		}
		args := append(parts[1:], req.Prompt)
		return parts[0], args, nil
	}
}

// ParseStreamLine normalizes one stdout NDJSON (or plain text) line from Claude,
// Gemini, Codex, or custom runners into one or more StreamEvents.
func ParseStreamLine(provider, line string) []StreamEvent {
	line = strings.TrimSpace(line)
	if line == "" {
		return nil
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(line), &obj); err != nil {
		return []StreamEvent{{Kind: "command", Text: line}}
	}

	evType := strings.ToLower(strVal(obj, "type"))
	sessionID := strVal(obj, "session_id")

	// Agy CLI emits {"event":"step_update","step_update":{...}} envelopes.
	if strings.EqualFold(strVal(obj, "event"), "step_update") {
		if su, ok := obj["step_update"].(map[string]any); ok {
			convID := strVal(su, "conversation_id")
			stepType := strings.ToLower(strVal(su, "step_type"))
			state := strings.ToUpper(strVal(su, "state"))
			var out []StreamEvent
			if usage, ok := su["usage"].(map[string]any); ok {
				if uEv, has := parseUsageMap(usage, 0, convID); has {
					out = append(out, uEv)
				}
			}
			switch stepType {
			case "tool":
				toolName := strVal(su, "tool_name")
				if state == "ACTIVE" || state == "DONE" {
					var paramsStr string
					if ti, ok := su["tool_info"].(map[string]any); ok {
						if p, ok := ti["parameters"]; ok {
							b, _ := json.Marshal(p)
							paramsStr = truncate(string(b), 350)
						}
					}
					if state == "ACTIVE" {
						out = append(out, StreamEvent{Kind: "tool_call", ToolName: toolName, ToolInput: paramsStr, SessionID: convID})
					} else {
						out = append(out, StreamEvent{Kind: "tool_result", ToolName: toolName, Text: "completed", SessionID: convID})
					}
				}
			case "agent_response":
				if txt := strings.TrimSpace(strVal(su, "text")); txt != "" {
					out = append(out, StreamEvent{Kind: "message", Text: txt, SessionID: convID})
				} else if state == "DONE" {
					out = append(out, StreamEvent{Kind: "status", Text: "Agent turn completed", SessionID: convID})
				}
			}
			if len(out) > 0 {
				return out
			}
		}
	}

	switch evType {
	case "init":
		// Gemini CLI stream-json session initialization envelope.
		model := strVal(obj, "model")
		label := "Session initialized"
		if model != "" {
			label = fmt.Sprintf("Session initialized (%s)", model)
		}
		return []StreamEvent{{
			Kind:      "status",
			Text:      label,
			SessionID: sessionID,
			Raw:       obj,
		}}

	case "system":
		return []StreamEvent{{
			Kind:      "status",
			Text:      fmt.Sprintf("Session initialized (%s)", strVal(obj, "subtype")),
			SessionID: sessionID,
			Raw:       obj,
		}}

	case "assistant":
		// Claude Code stream-json assistant turn with nested message.content[] blocks.
		var out []StreamEvent
		if msg, ok := obj["message"].(map[string]any); ok {
			if usage, ok := msg["usage"].(map[string]any); ok {
				if uEv, has := parseUsageMap(usage, 0, sessionID); has {
					out = append(out, uEv)
				}
			}
			if blocks, ok := msg["content"].([]any); ok {
				for _, b := range blocks {
					bm, ok := b.(map[string]any)
					if !ok {
						continue
					}
					switch strVal(bm, "type") {
					case "text":
						if txt := strings.TrimSpace(strVal(bm, "text")); txt != "" {
							out = append(out, StreamEvent{Kind: "message", Text: txt, SessionID: sessionID})
						}
					case "thinking":
						if txt := strings.TrimSpace(strVal(bm, "thinking")); txt != "" {
							out = append(out, StreamEvent{Kind: "thought", Text: truncate(txt, 500), SessionID: sessionID})
						}
					case "tool_use":
						rawIn, _ := json.Marshal(bm["input"])
						out = append(out, StreamEvent{
							Kind:      "tool_call",
							ToolName:  strVal(bm, "name"),
							ToolInput: truncate(string(rawIn), 400),
							SessionID: sessionID,
						})
					}
				}
			}
		}
		if len(out) > 0 {
			return out
		}

	case "tool_execution_start":
		// Pi Coding Agent (--mode json) tool call start envelope.
		rawIn, _ := json.Marshal(obj["args"])
		return []StreamEvent{{
			Kind:      "tool_call",
			ToolName:  firstNonEmpty(strVal(obj, "toolName"), strVal(obj, "tool_name"), strVal(obj, "name")),
			ToolInput: truncate(string(rawIn), 400),
			SessionID: sessionID,
		}}

	case "tool_execution_end":
		// Pi Coding Agent (--mode json) tool call end envelope.
		isErr, _ := obj["isError"].(bool)
		resTxt := strVal(obj, "result")
		if resTxt == "" && obj["result"] != nil {
			b, _ := json.Marshal(obj["result"])
			resTxt = string(b)
		}
		kind := "tool_result"
		if isErr {
			kind = "error"
		}
		return []StreamEvent{{
			Kind:      kind,
			ToolName:  firstNonEmpty(strVal(obj, "toolName"), strVal(obj, "tool_name"), strVal(obj, "name")),
			Text:      truncate(resTxt, 400),
			SessionID: sessionID,
		}}

	case "message_end", "turn_end":
		// Pi Coding Agent (--mode json) assistant message + token/cost summary.
		var out []StreamEvent
		if msg, ok := obj["message"].(map[string]any); ok {
			if usage, ok := msg["usage"].(map[string]any); ok {
				cost := 0.0
				if cm, ok := usage["cost"].(map[string]any); ok {
					cost = floatVal(cm, "total")
				}
				if uEv, has := parseUsageMap(usage, cost, sessionID); has {
					out = append(out, uEv)
				}
			}
			if blocks, ok := msg["content"].([]any); ok {
				for _, b := range blocks {
					bm, ok := b.(map[string]any)
					if !ok {
						continue
					}
					switch strVal(bm, "type") {
					case "text":
						if txt := strings.TrimSpace(strVal(bm, "text")); txt != "" {
							out = append(out, StreamEvent{Kind: "message", Text: txt, SessionID: sessionID})
						}
					case "thinking":
						if txt := strings.TrimSpace(strVal(bm, "thinking")); txt != "" {
							out = append(out, StreamEvent{Kind: "thought", Text: truncate(txt, 500), SessionID: sessionID})
						}
					}
				}
			}
		}
		if len(out) > 0 {
			return out
		}

	case "tool_use", "tool_call":
		rawIn, _ := json.Marshal(obj["parameters"])
		if string(rawIn) == "null" {
			rawIn, _ = json.Marshal(obj["input"])
		}
		return []StreamEvent{{
			Kind:      "tool_call",
			ToolName:  firstNonEmpty(strVal(obj, "tool_name"), strVal(obj, "name")),
			ToolInput: truncate(string(rawIn), 400),
			SessionID: sessionID,
		}}

	case "tool_result":
		return []StreamEvent{{
			Kind:      "tool_result",
			ToolName:  firstNonEmpty(strVal(obj, "tool_name"), strVal(obj, "name")),
			Text:      truncate(firstNonEmpty(strVal(obj, "output"), strVal(obj, "content")), 400),
			SessionID: sessionID,
		}}

	case "message":
		if strings.EqualFold(strVal(obj, "role"), "user") {
			return nil
		}
		isDelta, _ := obj["delta"].(bool)
		rawTxt := firstNonEmpty(strVal(obj, "content"), strVal(obj, "text"))
		if isDelta {
			if rawTxt != "" {
				return []StreamEvent{{Kind: "message", Text: rawTxt, Delta: true, SessionID: sessionID}}
			}
			return nil
		}
		if txt := strings.TrimSpace(rawTxt); txt != "" {
			return []StreamEvent{{Kind: "message", Text: txt, SessionID: sessionID}}
		}

	case "result", "turn.completed":
		var out []StreamEvent
		cost := floatVal(obj, "total_cost_usd")
		if cost == 0 {
			cost = floatVal(obj, "cost_usd")
		}
		if usage, ok := obj["usage"].(map[string]any); ok {
			if uEv, has := parseUsageMap(usage, cost, sessionID); has {
				out = append(out, uEv)
			}
		} else if stats, ok := obj["stats"].(map[string]any); ok {
			if uEv, has := parseUsageMap(stats, cost, sessionID); has {
				out = append(out, uEv)
			}
		} else if cost > 0 {
			out = append(out, StreamEvent{Kind: "usage", CostUSD: cost, SessionID: sessionID})
		}
		if resTxt := strings.TrimSpace(strVal(obj, "result")); resTxt != "" {
			out = append(out, StreamEvent{Kind: "message", Text: resTxt, SessionID: sessionID})
		}
		if isErr, _ := obj["is_error"].(bool); isErr {
			out = append(out, StreamEvent{Kind: "error", Text: firstNonEmpty(strVal(obj, "result"), strVal(obj, "error")), SessionID: sessionID})
		}
		if len(out) > 0 {
			return out
		}

	case "error":
		return []StreamEvent{{
			Kind:      "error",
			Text:      firstNonEmpty(strVal(obj, "message"), strVal(obj, "error"), line),
			SessionID: sessionID,
		}}
	}

	// Codex item events or unrecognized structured JSON.
	if item, ok := obj["item"].(map[string]any); ok {
		itemType := strVal(item, "type")
		txt := firstNonEmpty(strVal(item, "text"), strVal(item, "command"), strVal(item, "aggregated_output"))
		if txt != "" {
			kind := "message"
			if strings.Contains(itemType, "command") {
				kind = "command"
			}
			return []StreamEvent{{Kind: kind, ToolName: itemType, Text: truncate(txt, 500), SessionID: sessionID}}
		}
	}

	return []StreamEvent{{Kind: "status", Text: truncate(line, 300), SessionID: sessionID, Raw: obj}}
}

func parseUsageMap(m map[string]any, cost float64, sessionID string) (StreamEvent, bool) {
	in := int64Val(m, "input_tokens")
	if in == 0 {
		in = int64Val(m, "input")
	}
	out := int64Val(m, "output_tokens")
	if out == 0 {
		out = int64Val(m, "output")
	}
	cache := int64Val(m, "cache_read_input_tokens")
	if cache == 0 {
		cache = int64Val(m, "cache_read_tokens")
	}
	if cache == 0 {
		cache = int64Val(m, "cached_input_tokens")
	}
	if cache == 0 {
		cache = int64Val(m, "cacheRead")
	}
	if cache == 0 {
		cache = int64Val(m, "cached")
	}
	if in == 0 && out == 0 && cache == 0 && cost == 0 {
		return StreamEvent{}, false
	}
	return StreamEvent{
		Kind:            "usage",
		SessionID:       sessionID,
		TokensIn:        in,
		TokensOut:       out,
		CacheReadTokens: cache,
		CostUSD:         cost,
	}, true
}

// LocalExecRunner launches real OS subprocesses with process-group isolation (Setpgid).
type LocalExecRunner struct{}

func NewLocalExecRunner() *LocalExecRunner { return &LocalExecRunner{} }

type localHandle struct {
	cmd      *exec.Cmd
	events   chan StreamEvent
	done     chan RunResult
	cancelMu sync.Mutex
	canceled bool
	cancelFn context.CancelFunc
}

func (r *LocalExecRunner) Start(ctx context.Context, req RunRequest) (RunHandle, error) {
	bin, args, err := BuildCommand(req)
	if err != nil {
		return nil, err
	}
	runCtx := ctx
	var cancel context.CancelFunc
	if req.Timeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, req.Timeout)
	} else {
		runCtx, cancel = context.WithCancel(ctx)
	}

	extraEnv := append([]string(nil), req.ExtraEnv...)
	var binDirs []string
	if strings.TrimSpace(req.ToolsBinDir) != "" {
		binDirs = append(binDirs, strings.TrimSpace(req.ToolsBinDir))
	}
	for _, d := range req.ExtraBinDirs {
		if trimmed := strings.TrimSpace(d); trimmed != "" {
			binDirs = append(binDirs, trimmed)
		}
	}
	if len(binDirs) > 0 {
		if !filepath.IsAbs(bin) && !strings.ContainsRune(bin, os.PathSeparator) {
			for _, dir := range binDirs {
				candidate := filepath.Join(dir, bin)
				if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
					bin = candidate
					break
				}
			}
		}
		pathPrefix := strings.Join(binDirs, string(os.PathListSeparator))
		curPath := os.Getenv("PATH")
		if curPath != "" {
			extraEnv = append(extraEnv, "PATH="+pathPrefix+string(os.PathListSeparator)+curPath)
		} else {
			extraEnv = append(extraEnv, "PATH="+pathPrefix)
		}
	}

	cmd := exec.Command(bin, args...)
	if req.WorkDir != "" {
		cmd.Dir = req.WorkDir
	}
	cmd.Env = ScrubbedEnv(extraEnv...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("runner: stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("runner: stderr pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("runner: start %q: %w", bin, err)
	}

	h := &localHandle{
		cmd:      cmd,
		events:   make(chan StreamEvent, 128),
		done:     make(chan RunResult, 1),
		cancelFn: cancel,
	}

	// Watch context cancellation/timeout to terminate the entire process group cleanly.
	go func() {
		<-runCtx.Done()
		_ = h.terminateGroup()
	}()

	go h.pump(runCtx, req.Provider, stdout, stderr)
	return h, nil
}

func (h *localHandle) Events() <-chan StreamEvent { return h.events }
func (h *localHandle) Wait() RunResult            { return <-h.done }

func (h *localHandle) Cancel() error {
	h.cancelMu.Lock()
	h.canceled = true
	h.cancelMu.Unlock()
	h.cancelFn()
	return h.terminateGroup()
}

func (h *localHandle) terminateGroup() error {
	if h.cmd == nil || h.cmd.Process == nil {
		return nil
	}
	pgid := h.cmd.Process.Pid
	// Graceful SIGTERM to entire process group, then SIGKILL fallback.
	_ = syscall.Kill(-pgid, syscall.SIGTERM)
	time.AfterFunc(2*time.Second, func() {
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
	})
	return nil
}

func (h *localHandle) pump(ctx context.Context, provider string, stdout, stderr io.ReadCloser) {
	defer close(h.events)
	defer h.cancelFn()

	var res RunResult
	var stderrBuf strings.Builder
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		sc := bufio.NewScanner(io.LimitReader(stderr, 256<<10))
		sc.Buffer(make([]byte, 0, 16*1024), 256*1024)
		for sc.Scan() {
			txt := strings.TrimSpace(sc.Text())
			if txt == "" {
				continue
			}
			if stderrBuf.Len() < 4096 {
				stderrBuf.WriteString(txt + "\n")
			}
			h.emit(StreamEvent{Kind: "error", Text: truncate(txt, 500)})
		}
	}()

	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		parsed := ParseStreamLine(provider, sc.Text())
		for _, ev := range parsed {
			if ev.SessionID != "" {
				res.SessionID = ev.SessionID
			}
			if ev.Kind == "usage" {
				// Use max/latest cumulative figures from stream-json result, or add delta.
				if ev.TokensIn > res.TokensIn {
					res.TokensIn = ev.TokensIn
				}
				if ev.TokensOut > res.TokensOut {
					res.TokensOut = ev.TokensOut
				}
				if ev.CacheReadTokens > res.CacheReadTokens {
					res.CacheReadTokens = ev.CacheReadTokens
				}
				if ev.CostUSD > res.CostUSD {
					res.CostUSD = ev.CostUSD
				}
			}
			if ev.Kind == "message" && ev.Text != "" {
				if ev.Delta {
					res.LastMessage += ev.Text
				} else {
					res.LastMessage = ev.Text
				}
			}
			if ev.Kind == "error" && ev.Text != "" {
				res.ErrorSummary = ev.Text
			}
			h.emit(ev)
		}
	}

	wg.Wait()
	err := h.cmd.Wait()

	h.cancelMu.Lock()
	res.Canceled = h.canceled
	h.cancelMu.Unlock()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		res.TimedOut = true
	}

	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			res.ExitCode = exitErr.ExitCode()
		} else {
			res.ExitCode = 1
		}
		if res.ErrorSummary == "" {
			res.ErrorSummary = strings.TrimSpace(stderrBuf.String())
			if res.ErrorSummary == "" {
				res.ErrorSummary = err.Error()
			}
		}
	}

	h.done <- res
}

func (h *localHandle) emit(ev StreamEvent) {
	select {
	case h.events <- ev:
	default:
	}
}

func strVal(m map[string]any, key string) string {
	v, _ := m[key].(string)
	return v
}

func floatVal(m map[string]any, key string) float64 {
	if v, ok := m[key].(float64); ok {
		return v
	}
	return 0
}

func int64Val(m map[string]any, key string) int64 {
	if v, ok := m[key].(float64); ok {
		return int64(v)
	}
	return 0
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}
