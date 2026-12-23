// Package mcp implements Cadence's slim, zero-duplication Model Context Protocol
// server (Streamable HTTP JSON-RPC 2.0 + daemon-proxied stdio bridge) and
// zero-config .mcp.json reconciler. Every tool delegates straight to internal/service.
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/fabianrwx/cadence/internal/domain"
	"github.com/fabianrwx/cadence/internal/service"
	"github.com/fabianrwx/cadence/internal/store"
)

const ProtocolVersion = "2024-11-05"

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type toolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// Server handles token-authenticated MCP JSON-RPC calls pinned to one project.
type Server struct {
	svc *service.Service
}

func NewServer(svc *service.Service) *Server {
	return &Server{svc: svc}
}

// ServeHTTP handles POST /mcp authenticated by Bearer or ?token=<project-api-token>.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	token := extractToken(r)
	proj, err := s.svc.AuthenticateProjectToken(r.Context(), token)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(rpcResponse{
			JSONRPC: "2.0",
			Error:   &rpcError{Code: -32001, Message: "invalid or missing project MCP token"},
		})
		return
	}

	var req rpcRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&req); err != nil {
		writeRPC(w, rpcResponse{JSONRPC: "2.0", Error: &rpcError{Code: -32700, Message: "parse error"}})
		return
	}

	resp := s.handleRPC(r.Context(), proj, req)
	if len(req.ID) == 0 && resp.Error == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	writeRPC(w, resp)
}

func (s *Server) handleRPC(ctx context.Context, proj store.Project, req rpcRequest) rpcResponse {
	switch req.Method {
	case "initialize":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": ProtocolVersion,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]string{"name": "cadence", "version": "0.1.0"},
			},
		}
	case "notifications/initialized", "ping":
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}
	case "tools/list":
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{"tools": toolCatalog()}}
	case "tools/call":
		var params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32602, Message: "invalid tool params"}}
		}
		out, isErr := s.callTool(ctx, proj, params.Name, params.Arguments)
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"content": []map[string]string{{"type": "text", "text": out}},
				"isError": isErr,
			},
		}
	default:
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32601, Message: "method not found: " + req.Method}}
	}
}

func (s *Server) callTool(ctx context.Context, proj store.Project, name string, args map[string]any) (string, bool) {
	argStr := func(k string) string {
		v, _ := args[k].(string)
		return strings.TrimSpace(v)
	}
	argInt := func(k string) int {
		if v, ok := args[k].(float64); ok {
			return int(v)
		}
		return 0
	}
	encode := func(v any, err error) (string, bool) {
		if err != nil {
			return err.Error(), true
		}
		b, _ := json.MarshalIndent(v, "", "  ")
		return string(b), false
	}

	switch name {
	case "cadence_list_board":
		issues, err := s.svc.Store().ListIssues(ctx, proj.ID)
		return encode(issues, err)

	case "cadence_get_issue":
		iss, err := s.svc.Store().GetIssue(ctx, proj.ID, argStr("issue_key"))
		if err != nil {
			return encode(nil, err)
		}
		comments, _ := s.svc.Store().ListComments(ctx, iss.ID)
		return encode(map[string]any{"issue": iss, "comments": comments}, nil)

	case "cadence_create_epic":
		return encode(s.svc.CreateEpic(ctx, proj.Key, "", service.CreateEpicInput{
			Title:       argStr("title"),
			Description: argStr("description"),
			Color:       argStr("color"),
		}))

	case "cadence_create_issue":
		epicID := argStr("epic_id")
		if epicID != "" {
			if epics, err := s.svc.Store().ListEpics(ctx, proj.ID, proj.Key); err == nil {
				for _, ep := range epics {
					if ep.ID == epicID || strings.EqualFold(ep.Key, epicID) {
						epicID = ep.ID
						break
					}
				}
			}
		}
		var acs []store.AcceptanceCriterion
		if rawAC, ok := args["acceptance_criteria"].([]any); ok {
			for i, item := range rawAC {
				switch v := item.(type) {
				case string:
					if txt := strings.TrimSpace(v); txt != "" {
						acs = append(acs, store.AcceptanceCriterion{ID: fmt.Sprintf("ac-%d", i+1), Text: txt})
					}
				case map[string]any:
					if txt, _ := v["text"].(string); strings.TrimSpace(txt) != "" {
						acs = append(acs, store.AcceptanceCriterion{ID: fmt.Sprintf("ac-%d", i+1), Text: strings.TrimSpace(txt)})
					}
				}
			}
		}
		return encode(s.svc.CreateIssue(ctx, proj.Key, "", service.CreateIssueInput{
			EpicID:             epicID,
			IssueType:          domain.IssueType(argStr("issue_type")),
			Title:              argStr("title"),
			Description:        argStr("description"),
			AcceptanceCriteria: acs,
			Discipline:         domain.Discipline(argStr("discipline")),
			Priority:           domain.Priority(argStr("priority")),
			StoryPoints:        argInt("story_points"),
			Status:             domain.IssueStatus(argStr("status")),
		}))

	case "cadence_add_dependency":
		return encode(s.svc.AddIssueDependency(ctx, proj.Key, argStr("issue_key"), argStr("depends_on_key"), "blocks"))

	case "cadence_refine_issue":
		var acList []string
		if rawAC, ok := args["acceptance_criteria"].([]any); ok {
			for _, item := range rawAC {
				if str, ok := item.(string); ok {
					acList = append(acList, str)
				}
			}
		}
		return encode(s.svc.RefineIssueSpecFields(
			ctx, proj.Key, argStr("issue_key"), argStr("description"), acList, argInt("story_points"), domain.Discipline(argStr("discipline")),
		))

	case "cadence_claim_issue":
		return encode(s.svc.ClaimIssue(ctx, proj.Key, argStr("issue_key"), argStr("agent_handle")))

	case "cadence_submit_for_review":
		return encode(s.svc.SubmitForReview(ctx, proj.Key, argStr("issue_key"), argStr("agent_handle"), argStr("summary")))

	case "cadence_submit_qa_verdict":
		feedback := argStr("feedback")
		if feedback == "" {
			feedback = argStr("notes")
		}
		var verified []string
		if rawV, ok := args["verified_criteria"].([]any); ok {
			for _, item := range rawV {
				if str, ok := item.(string); ok && strings.TrimSpace(str) != "" {
					verified = append(verified, strings.TrimSpace(str))
				}
			}
		}
		return encode(s.svc.SubmitQAVerdict(ctx, proj.Key, argStr("issue_key"), argStr("reviewer_handle"), argStr("verdict"), feedback, verified...))

	case "cadence_report_blocked":
		return encode(s.svc.ReportBlocked(ctx, proj.Key, argStr("issue_key"), argStr("agent_handle"), argStr("reason")))

	case "cadence_post_comment":
		iss, err := s.svc.Store().GetIssue(ctx, proj.ID, argStr("issue_key"))
		if err != nil {
			return encode(nil, err)
		}
		var agentID string
		if handle := argStr("agent_handle"); handle != "" {
			if ag, err := s.svc.Store().GetAgentByHandle(ctx, proj.ID, strings.TrimPrefix(handle, "@")); err == nil {
				agentID = ag.ID
			}
		}
		cmt, err := s.svc.Store().CreateComment(ctx, store.IssueComment{
			ID:            uuid.NewString(),
			ProjectID:     proj.ID,
			IssueID:       iss.ID,
			AuthorAgentID: agentID,
			Kind:          domain.CommentRegular,
			Body:          argStr("body"),
			FilePath:      argStr("file_path"),
			LineNumber:    argInt("line_number"),
		})
		return encode(cmt, err)

	case "cadence_record_memory":
		var srcIssueID string
		if key := argStr("issue_key"); key != "" {
			if iss, err := s.svc.Store().GetIssue(ctx, proj.ID, key); err == nil {
				srcIssueID = iss.ID
			}
		}
		return encode(s.svc.Store().CreateMemory(ctx, store.Memory{
			ID:            uuid.NewString(),
			ProjectID:     proj.ID,
			Scope:         "project",
			SourceIssueID: srcIssueID,
			SourceKind:    "manual",
			Category:      argStr("category"),
			FilePattern:   argStr("file_pattern"),
			ErrorEvidence: argStr("error_evidence"),
			Lesson:        argStr("lesson"),
			Effective:     true,
		}))

	case "cadence_list_memories":
		return encode(s.svc.Store().ListEffectiveMemories(ctx, proj.ID, 30))

	default:
		return "unknown tool: " + name, true
	}
}

// RunStdioProxy forwards newline-delimited JSON-RPC over stdin/stdout to the
// running Cadence daemon's POST /mcp endpoint, so stdio agents NEVER open a
// second OS-level SQLite connection.
func RunStdioProxy(ctx context.Context, endpointURL, token string, stdin io.Reader, stdout io.Writer) error {
	client := &http.Client{}
	sc := bufio.NewScanner(stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointURL, bytes.NewReader([]byte(line)))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := client.Do(req)
		if err != nil {
			return fmt.Errorf("mcp proxy request: %w", err)
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		_ = resp.Body.Close()
		if len(bytes.TrimSpace(body)) > 0 {
			if _, err := fmt.Fprintf(stdout, "%s\n", bytes.TrimSpace(body)); err != nil {
				return err
			}
		}
	}
	return sc.Err()
}

func extractToken(r *http.Request) string {
	if authz := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(strings.ToLower(authz), "bearer ") {
		return strings.TrimSpace(authz[7:])
	}
	return strings.TrimSpace(r.URL.Query().Get("token"))
}

func writeRPC(w http.ResponseWriter, resp rpcResponse) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(resp)
}

func toolCatalog() []toolDef {
	obj := func(props map[string]any, req ...string) map[string]any {
		m := map[string]any{"type": "object", "properties": props}
		if len(req) > 0 {
			m["required"] = req
		}
		return m
	}
	str := func(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
	num := func(desc string) map[string]any { return map[string]any{"type": "integer", "description": desc} }

	return []toolDef{
		{Name: "cadence_list_board", Description: "List all issues on the current project's board.", InputSchema: obj(map[string]any{})},
		{Name: "cadence_get_issue", Description: "Fetch an issue and its comments by key (e.g. CORE-42).", InputSchema: obj(map[string]any{"issue_key": str("Issue key")}, "issue_key")},
		{Name: "cadence_create_epic", Description: "Create a new Epic with an automated integration branch.", InputSchema: obj(map[string]any{"title": str("Epic title"), "description": str("Scope"), "color": str("Hex color")}, "title")},
		{Name: "cadence_create_issue", Description: "Create a Story, Task, Bug, or Spike.", InputSchema: obj(map[string]any{
			"title":               str("Summary"),
			"description":         str("Details"),
			"epic_id":             str("Optional epic UUID or key (e.g. EP-1)"),
			"issue_type":          str("story|task|bug|spike"),
			"discipline":          str("backend|frontend|fullstack|devops|qa|security|data|docs|general"),
			"priority":            str("highest|high|medium|low"),
			"story_points":        num("Points"),
			"status":              str("backlog|todo"),
			"acceptance_criteria": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Verifiable acceptance criteria checklist"},
		}, "title")},
		{Name: "cadence_add_dependency", Description: "Mark issue_key as blocked by depends_on_key (cycle-safe, same-project).", InputSchema: obj(map[string]any{"issue_key": str("Dependent issue key"), "depends_on_key": str("Prerequisite issue key")}, "issue_key", "depends_on_key")},
		{Name: "cadence_refine_issue", Description: "Enrich an issue specification with concrete description, acceptance criteria, story points, and discipline (never mutates status).", InputSchema: obj(map[string]any{
			"issue_key":           str("Issue key (e.g. CORE-12)"),
			"description":         str("Detailed technical specification with target files and edge cases"),
			"acceptance_criteria": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Verifiable acceptance criteria checklist"},
			"story_points":        num("Fibonacci story point estimate (1, 2, 3, 5, 8)"),
			"discipline":          str("backend|frontend|fullstack|devops|qa|security|data|docs|general"),
		}, "issue_key")},
		{Name: "cadence_claim_issue", Description: "Atomically claim a backlog/todo issue for an agent handle.", InputSchema: obj(map[string]any{"issue_key": str("Issue key"), "agent_handle": str("Agent handle")}, "issue_key", "agent_handle")},
		{Name: "cadence_submit_for_review", Description: "Submit an in_progress issue for QA review (rejects empty branches).", InputSchema: obj(map[string]any{"issue_key": str("Issue key"), "agent_handle": str("Agent handle"), "summary": str("Implementation & test summary")}, "issue_key", "agent_handle")},
		{Name: "cadence_submit_qa_verdict", Description: "Submit independent QA verdict (PASS checks off acceptance criteria & queues merge; CHANGES_REQUESTED updates partial criteria & returns to dev or escalates).", InputSchema: obj(map[string]any{
			"issue_key":         str("Issue key"),
			"reviewer_handle":   str("Reviewer handle"),
			"verdict":           str("PASS or CHANGES_REQUESTED"),
			"feedback":          str("Verification notes"),
			"verified_criteria": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional list of acceptance criterion IDs verified as passing (all checked automatically on PASS when omitted)"},
		}, "issue_key", "reviewer_handle", "verdict")},
		{Name: "cadence_report_blocked", Description: "Escalate an issue requiring human intervention.", InputSchema: obj(map[string]any{"issue_key": str("Issue key"), "agent_handle": str("Agent handle"), "reason": str("Why blocked")}, "issue_key", "reason")},
		{Name: "cadence_post_comment", Description: "Post a comment or inline diff review note on an issue.", InputSchema: obj(map[string]any{"issue_key": str("Issue key"), "agent_handle": str("Agent handle"), "body": str("Comment markdown"), "file_path": str("Optional diff file path"), "line_number": num("Optional diff line")}, "issue_key", "body")},
		{Name: "cadence_record_memory", Description: "Persist a durable repository lesson for future agents.", InputSchema: obj(map[string]any{"lesson": str("Actionable lesson"), "category": str("Category"), "file_pattern": str("File/area"), "error_evidence": str("Observed error"), "issue_key": str("Optional source issue key")}, "lesson")},
		{Name: "cadence_list_memories", Description: "List effective project and globally promoted engineering lessons.", InputSchema: obj(map[string]any{})},
	}
}
