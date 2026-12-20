package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/fabianrwx/cadence/internal/mcp"
	"github.com/fabianrwx/cadence/internal/runner"
	"github.com/fabianrwx/cadence/internal/service"
	"github.com/fabianrwx/cadence/internal/store"
	"github.com/fabianrwx/cadence/internal/vcs"
	"github.com/fabianrwx/cadence/presets"
)

const sessionCookieName = "cadence_session"

// Server wires Cadence's HTTP API, SSE event stream, MCP server, runner
// controls, and embedded React SPA.
type Server struct {
	svc        *service.Service
	runs       *runner.Manager
	mcpSrv     *mcp.Server
	cfg        Config
	localUser  store.User
	spaFS      fs.FS
	loginLimit *loginLimiter
	handler    http.Handler
}

// NewServer creates a configured HTTP handler.
func NewServer(ctx context.Context, svc *service.Service, spaFS fs.FS, cfg Config) (*Server, error) {
	if cfg.AuthMode == "" {
		cfg.AuthMode = AuthLocal
	}
	if cfg.SessionTTL <= 0 {
		cfg.SessionTTL = 7 * 24 * time.Hour
	}

	s := &Server{
		svc:        svc,
		runs:       runner.NewManager(svc.Store(), svc.Bus(), nil),
		mcpSrv:     mcp.NewServer(svc),
		cfg:        cfg,
		spaFS:      spaFS,
		loginLimit: newLoginLimiter(10, time.Minute),
	}

	if cfg.AuthMode == AuthLocal {
		u, err := svc.EnsureLocalUser(ctx)
		if err != nil {
			return nil, fmt.Errorf("api: ensure local user: %w", err)
		}
		s.localUser = u
	}

	mux := http.NewServeMux()
	// Public health & auth
	mux.HandleFunc("GET /api/healthz", s.handleHealthz)
	mux.HandleFunc("GET /api/auth/me", s.handleAuthMe)
	mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/auth/logout", s.handleLogout)
	// Token-authenticated MCP Streamable HTTP endpoint (never uses session cookies or per-req tx).
	mux.Handle("/mcp", s.mcpSrv)

	// Protected API routes (deny-by-default in team mode via wrapAPI)
	apiMux := http.NewServeMux()
	apiMux.HandleFunc("GET /api/presets/agents", s.handleListAgentPresets)

	apiMux.HandleFunc("GET /api/projects", s.handleListProjects)
	apiMux.HandleFunc("POST /api/projects", s.handleCreateProject)
	apiMux.HandleFunc("GET /api/projects/{key}", s.handleGetProject)
	apiMux.HandleFunc("PATCH /api/projects/{key}", s.handleUpdateProject)
	apiMux.HandleFunc("DELETE /api/projects/{key}", s.handleDeleteProject)

	apiMux.HandleFunc("GET /api/projects/{key}/events", s.handleSSE)
	apiMux.HandleFunc("GET /api/projects/{key}/dag", s.handleGetDAG)
	apiMux.HandleFunc("GET /api/projects/{key}/worktrees", s.handleListWorktrees)
	apiMux.HandleFunc("GET /api/projects/{key}/audit", s.handleListAudit)

	apiMux.HandleFunc("GET /api/projects/{key}/epics", s.handleListEpics)
	apiMux.HandleFunc("POST /api/projects/{key}/epics", s.handleCreateEpic)
	apiMux.HandleFunc("PATCH /api/projects/{key}/epics/{epicId}", s.handleUpdateEpic)
	apiMux.HandleFunc("DELETE /api/projects/{key}/epics/{epicId}", s.handleDeleteEpic)

	apiMux.HandleFunc("GET /api/projects/{key}/issues", s.handleListIssues)
	apiMux.HandleFunc("POST /api/projects/{key}/issues", s.handleCreateIssue)
	apiMux.HandleFunc("GET /api/projects/{key}/issues/{issueKey}", s.handleGetIssueDetail)
	apiMux.HandleFunc("PATCH /api/projects/{key}/issues/{issueKey}", s.handleUpdateIssue)
	apiMux.HandleFunc("DELETE /api/projects/{key}/issues/{issueKey}", s.handleDeleteIssue)

	apiMux.HandleFunc("POST /api/projects/{key}/issues/{issueKey}/dependencies", s.handleAddDependency)
	apiMux.HandleFunc("DELETE /api/projects/{key}/issues/{issueKey}/dependencies/{dependsOnId}", s.handleRemoveDependency)

	apiMux.HandleFunc("GET /api/projects/{key}/issues/{issueKey}/comments", s.handleListComments)
	apiMux.HandleFunc("POST /api/projects/{key}/issues/{issueKey}/comments", s.handleAddComment)
	apiMux.HandleFunc("POST /api/projects/{key}/issues/{issueKey}/dispatch", s.handleDispatchIssue)
	apiMux.HandleFunc("GET /api/projects/{key}/issues/{issueKey}/diff", s.handleGetIssueDiff)
	apiMux.HandleFunc("GET /api/projects/{key}/runs/{runId}/events", s.handleListRunEvents)
	apiMux.HandleFunc("POST /api/projects/{key}/runs/{runId}/cancel", s.handleCancelRun)
	apiMux.HandleFunc("POST /api/projects/{key}/mcp/token", s.handleRotateMCPToken)

	apiMux.HandleFunc("GET /api/projects/{key}/agents", s.handleListAgents)
	apiMux.HandleFunc("POST /api/projects/{key}/agents", s.handleCreateAgent)
	apiMux.HandleFunc("PATCH /api/projects/{key}/agents/{agentId}", s.handleUpdateAgent)
	apiMux.HandleFunc("DELETE /api/projects/{key}/agents/{agentId}", s.handleDeleteAgent)

	mux.Handle("/api/", s.requireAuth(apiMux))
	mux.Handle("/", s.spaHandler())

	s.handler = withSecurityHeaders(mux)
	return s, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !verifySameOrigin(r) {
			writeError(w, http.StatusForbidden, "cross-origin request rejected")
			return
		}
		if s.cfg.AuthMode == AuthLocal {
			ctx := context.WithValue(r.Context(), userCtxKey, s.localUser)
			next.ServeHTTP(w, r.WithContext(ctx))
			return
		}
		c, err := r.Cookie(sessionCookieName)
		if err != nil || c.Value == "" {
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		u, err := s.svc.ValidateSession(r.Context(), c.Value)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "invalid or expired session")
			return
		}
		ctx := context.WithValue(r.Context(), userCtxKey, u)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "auth_mode": string(s.cfg.AuthMode)})
}

func (s *Server) handleAuthMe(w http.ResponseWriter, r *http.Request) {
	if s.cfg.AuthMode == AuthLocal {
		writeJSON(w, http.StatusOK, map[string]any{"auth_mode": AuthLocal, "user": s.localUser})
		return
	}
	c, err := r.Cookie(sessionCookieName)
	if err != nil || c.Value == "" {
		writeError(w, http.StatusUnauthorized, "not signed in")
		return
	}
	u, err := s.svc.ValidateSession(r.Context(), c.Value)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "invalid or expired session")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"auth_mode": AuthTeam, "user": u})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !verifySameOrigin(r) {
		writeError(w, http.StatusForbidden, "cross-origin request rejected")
		return
	}
	if !s.loginLimit.Allow(r) {
		writeError(w, http.StatusTooManyRequests, "too many login attempts; try again shortly")
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	u, rawToken, err := s.svc.Login(r.Context(), req.Username, req.Password, s.cfg.SessionTTL)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "invalid username or password")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    rawToken,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(s.cfg.SessionTTL.Seconds()),
	})
	writeJSON(w, http.StatusOK, map[string]any{"user": u})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if !verifySameOrigin(r) {
		writeError(w, http.StatusForbidden, "cross-origin request rejected")
		return
	}
	if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
		_ = s.svc.Logout(r.Context(), c.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// --- Projects ---

func (s *Server) handleListAgentPresets(w http.ResponseWriter, _ *http.Request) {
	list, err := presets.DefaultAgents()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	list, err := s.svc.Store().ListProjects(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	var in service.CreateProjectInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	proj, err := s.svc.CreateProject(r.Context(), in)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, proj)
}

func (s *Server) handleGetProject(w http.ResponseWriter, r *http.Request) {
	proj, err := s.svc.Store().GetProjectByKeyOrID(r.Context(), r.PathValue("key"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, proj)
}

func (s *Server) handleUpdateProject(w http.ResponseWriter, r *http.Request) {
	var in service.UpdateProjectInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	proj, err := s.svc.UpdateProject(r.Context(), r.PathValue("key"), in)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, proj)
}

func (s *Server) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	proj, err := s.svc.Store().GetProjectByKeyOrID(r.Context(), r.PathValue("key"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	if err := s.svc.Store().DeleteProject(r.Context(), proj.ID); err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

// --- Live SSE ---

func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
	proj, err := s.svc.Store().GetProjectByKeyOrID(r.Context(), r.PathValue("key"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	_, _ = fmt.Fprintf(w, "event: connected\ndata: {\"project_id\":%q}\n\n", proj.ID)
	flusher.Flush()

	ch, unsub := s.svc.Bus().Subscribe(proj.ID)
	defer unsub()

	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			_, _ = fmt.Fprint(w, ": heartbeat\n\n")
			flusher.Flush()
		case ev, ok := <-ch:
			if !ok {
				return
			}
			b, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, b)
			flusher.Flush()
		}
	}
}

// --- Epics & DAG ---

func (s *Server) handleListEpics(w http.ResponseWriter, r *http.Request) {
	proj, err := s.svc.Store().GetProjectByKeyOrID(r.Context(), r.PathValue("key"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	epics, err := s.svc.Store().ListEpics(r.Context(), proj.ID, proj.Key)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, epics)
}

func (s *Server) handleCreateEpic(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r.Context())
	var in service.CreateEpicInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	ep, err := s.svc.CreateEpic(r.Context(), r.PathValue("key"), u.ID, in)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, ep)
}

func (s *Server) handleUpdateEpic(w http.ResponseWriter, r *http.Request) {
	proj, err := s.svc.Store().GetProjectByKeyOrID(r.Context(), r.PathValue("key"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	var req struct {
		Title       string `json:"title"`
		Description string `json:"description"`
		Color       string `json:"color"`
		Status      string `json:"status"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	epics, err := s.svc.Store().ListEpics(r.Context(), proj.ID, proj.Key)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var target *store.Epic
	for i := range epics {
		if epics[i].ID == r.PathValue("epicId") {
			target = &epics[i]
			break
		}
	}
	if target == nil {
		writeError(w, http.StatusNotFound, "epic not found")
		return
	}
	if strings.TrimSpace(req.Title) != "" {
		target.Title = strings.TrimSpace(req.Title)
	}
	target.Description = req.Description
	if req.Color != "" {
		target.Color = req.Color
	}
	if req.Status != "" {
		target.Status = req.Status
	}
	updated, err := s.svc.Store().UpdateEpic(r.Context(), *target)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteEpic(w http.ResponseWriter, r *http.Request) {
	proj, err := s.svc.Store().GetProjectByKeyOrID(r.Context(), r.PathValue("key"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	if err := s.svc.Store().DeleteEpic(r.Context(), proj.ID, r.PathValue("epicId")); err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *Server) handleGetDAG(w http.ResponseWriter, r *http.Request) {
	proj, err := s.svc.Store().GetProjectByKeyOrID(r.Context(), r.PathValue("key"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	graph, err := s.svc.BuildProjectDAG(r.Context(), proj.ID, r.URL.Query().Get("epic_id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, graph)
}

// --- Issues ---

func (s *Server) handleListIssues(w http.ResponseWriter, r *http.Request) {
	proj, err := s.svc.Store().GetProjectByKeyOrID(r.Context(), r.PathValue("key"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	issues, err := s.svc.Store().ListIssues(r.Context(), proj.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	deps, err := s.svc.Store().ListProjectDependencies(r.Context(), proj.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"issues":       issues,
		"dependencies": deps,
	})
}

func (s *Server) handleCreateIssue(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r.Context())
	var in service.CreateIssueInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	iss, err := s.svc.CreateIssue(r.Context(), r.PathValue("key"), u.ID, in)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, iss)
}

func (s *Server) handleGetIssueDetail(w http.ResponseWriter, r *http.Request) {
	proj, err := s.svc.Store().GetProjectByKeyOrID(r.Context(), r.PathValue("key"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	iss, err := s.svc.Store().GetIssue(r.Context(), proj.ID, r.PathValue("issueKey"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	comments, err := s.svc.Store().ListComments(r.Context(), iss.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	history, err := s.svc.Store().ListHistory(r.Context(), iss.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	runs, err := s.svc.Store().ListRunsByIssue(r.Context(), iss.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	allDeps, err := s.svc.Store().ListProjectDependencies(r.Context(), proj.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	blockedBy := make([]store.IssueDependency, 0)
	blocks := make([]store.IssueDependency, 0)
	for _, d := range allDeps {
		if d.IssueID == iss.ID {
			blockedBy = append(blockedBy, d)
		}
		if d.DependsOnIssueID == iss.ID {
			blocks = append(blocks, d)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"issue":      iss,
		"comments":   comments,
		"history":    history,
		"runs":       runs,
		"blocked_by": blockedBy,
		"blocks":     blocks,
	})
}

func (s *Server) handleUpdateIssue(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r.Context())
	var in service.UpdateIssueInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	iss, err := s.svc.UpdateIssue(r.Context(), r.PathValue("key"), r.PathValue("issueKey"), u.ID, in)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, iss)
}

func (s *Server) handleDeleteIssue(w http.ResponseWriter, r *http.Request) {
	proj, err := s.svc.Store().GetProjectByKeyOrID(r.Context(), r.PathValue("key"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	iss, err := s.svc.Store().GetIssue(r.Context(), proj.ID, r.PathValue("issueKey"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	if err := s.svc.Store().DeleteIssue(r.Context(), proj.ID, iss.ID); err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *Server) handleAddDependency(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DependsOnID string `json:"depends_on_issue_id"`
		LinkType    string `json:"link_type"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	dep, err := s.svc.AddIssueDependency(r.Context(), r.PathValue("key"), r.PathValue("issueKey"), req.DependsOnID, req.LinkType)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, dep)
}

func (s *Server) handleRemoveDependency(w http.ResponseWriter, r *http.Request) {
	proj, err := s.svc.Store().GetProjectByKeyOrID(r.Context(), r.PathValue("key"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	iss, err := s.svc.Store().GetIssue(r.Context(), proj.ID, r.PathValue("issueKey"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	if err := s.svc.Store().RemoveDependency(r.Context(), proj.ID, iss.ID, r.PathValue("dependsOnId")); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *Server) handleListComments(w http.ResponseWriter, r *http.Request) {
	proj, err := s.svc.Store().GetProjectByKeyOrID(r.Context(), r.PathValue("key"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	iss, err := s.svc.Store().GetIssue(r.Context(), proj.ID, r.PathValue("issueKey"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	comments, err := s.svc.Store().ListComments(r.Context(), iss.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, comments)
}

func (s *Server) handleAddComment(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r.Context())
	var in service.AddCommentInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	res, err := s.svc.AddComment(r.Context(), r.PathValue("key"), r.PathValue("issueKey"), u.ID, in)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

func (s *Server) handleGetIssueDiff(w http.ResponseWriter, r *http.Request) {
	proj, err := s.svc.Store().GetProjectByKeyOrID(r.Context(), r.PathValue("key"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	iss, err := s.svc.Store().GetIssue(r.Context(), proj.ID, r.PathValue("issueKey"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	if proj.RootDir == "" || iss.BranchName == "" {
		writeJSON(w, http.StatusOK, map[string]any{"diff": "", "available": false})
		return
	}
	diff, err := vcs.DiffBranch(r.Context(), proj.RootDir, iss.BranchName, proj.DefaultBranch)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"diff": "", "available": false, "reason": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"diff": diff, "available": true})
}

func (s *Server) handleListRunEvents(w http.ResponseWriter, r *http.Request) {
	events, err := s.svc.Store().ListRunEvents(r.Context(), r.PathValue("runId"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, events)
}

func (s *Server) handleDispatchIssue(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AgentID    string `json:"agent_id"`
		Kind       string `json:"kind"`
		Prompt     string `json:"prompt"`
		ResumeLast bool   `json:"resume_last"`
	}
	_ = decodeJSON(r, &req)
	baseURL := "http://" + r.Host
	if r.TLS != nil {
		baseURL = "https://" + r.Host
	}
	runRec, err := s.runs.Dispatch(r.Context(), runner.DispatchInput{
		ProjectKey: r.PathValue("key"),
		IssueKey:   r.PathValue("issueKey"),
		AgentID:    req.AgentID,
		Kind:       req.Kind,
		Prompt:     req.Prompt,
		BaseAPIURL: baseURL,
		ResumeLast: req.ResumeLast,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, runRec)
}

func (s *Server) handleCancelRun(w http.ResponseWriter, r *http.Request) {
	if err := s.runs.Cancel(r.PathValue("runId")); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"canceled": true})
}

func (s *Server) handleRotateMCPToken(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	proj, err := s.svc.Store().GetProjectByKeyOrID(r.Context(), key)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	rawTok, err := s.svc.RotateProjectAPIToken(r.Context(), proj.Key)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	baseURL := fmt.Sprintf("%s://%s", scheme, r.Host)
	reconciled := false
	if proj.RootDir != "" {
		if err := mcp.ReconcileProjectMCPConfig(r.Context(), proj.RootDir, baseURL, rawTok); err == nil {
			reconciled = true
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"token":            rawTok,
		"endpoint":         baseURL + "/mcp",
		"reconciled_file":  reconciled,
		"stdio_command":    mcp.CadenceCommand(),
	})
}

func (s *Server) handleListWorktrees(w http.ResponseWriter, r *http.Request) {
	proj, err := s.svc.Store().GetProjectByKeyOrID(r.Context(), r.PathValue("key"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	if proj.RootDir == "" {
		writeJSON(w, http.StatusOK, []vcs.WorktreeInfo{})
		return
	}
	list, err := vcs.ListWorktrees(r.Context(), proj.RootDir)
	if err != nil {
		writeJSON(w, http.StatusOK, []vcs.WorktreeInfo{})
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleListAudit(w http.ResponseWriter, r *http.Request) {
	proj, err := s.svc.Store().GetProjectByKeyOrID(r.Context(), r.PathValue("key"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	list, err := s.svc.Store().ListAuditEvents(r.Context(), proj.ID, 100)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// --- Agents ---

func (s *Server) handleListAgents(w http.ResponseWriter, r *http.Request) {
	proj, err := s.svc.Store().GetProjectByKeyOrID(r.Context(), r.PathValue("key"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	list, err := s.svc.Store().ListAgents(r.Context(), proj.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateAgent(w http.ResponseWriter, r *http.Request) {
	var in service.CreateAgentInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	ag, err := s.svc.CreateAgent(r.Context(), r.PathValue("key"), in)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, ag)
}

func (s *Server) handleUpdateAgent(w http.ResponseWriter, r *http.Request) {
	proj, err := s.svc.Store().GetProjectByKeyOrID(r.Context(), r.PathValue("key"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	agents, err := s.svc.Store().ListAgents(r.Context(), proj.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var target *store.Agent
	for i := range agents {
		if agents[i].ID == r.PathValue("agentId") {
			target = &agents[i]
			break
		}
	}
	if target == nil {
		writeError(w, http.StatusNotFound, "agent not found")
		return
	}
	var req struct {
		Name         *string `json:"name"`
		Model        *string `json:"model"`
		CLICommand   *string `json:"cli_command"`
		SystemPrompt *string `json:"system_prompt"`
		Status       *string `json:"status"`
		Enabled      *bool   `json:"enabled"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
		target.Name = strings.TrimSpace(*req.Name)
	}
	if req.Model != nil {
		target.Model = strings.TrimSpace(*req.Model)
	}
	if req.CLICommand != nil {
		target.CLICommand = strings.TrimSpace(*req.CLICommand)
	}
	if req.SystemPrompt != nil {
		target.SystemPrompt = *req.SystemPrompt
	}
	if req.Status != nil {
		target.Status = *req.Status
	}
	if req.Enabled != nil {
		target.Enabled = *req.Enabled
	}
	updated, err := s.svc.Store().UpdateAgent(r.Context(), *target)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteAgent(w http.ResponseWriter, r *http.Request) {
	proj, err := s.svc.Store().GetProjectByKeyOrID(r.Context(), r.PathValue("key"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	if err := s.svc.Store().DeleteAgent(r.Context(), proj.ID, r.PathValue("agentId")); err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, service.ErrValidation), errors.Is(err, service.ErrCrossProject):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, service.ErrUnauthorized):
		writeError(w, http.StatusUnauthorized, err.Error())
	case errors.Is(err, service.ErrForbidden):
		writeError(w, http.StatusForbidden, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, err.Error())
	}
}

func (s *Server) spaHandler() http.Handler {
	if s.spaFS == nil {
		return http.NotFoundHandler()
	}
	fileServer := http.FileServer(http.FS(s.spaFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clean := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if clean == "" {
			clean = "index.html"
		}
		if f, err := s.spaFS.Open(clean); err == nil {
			_ = f.Close()
			fileServer.ServeHTTP(w, r)
			return
		}
		// SPA fallback to index.html for client-side routes.
		idx, err := fs.ReadFile(s.spaFS, "index.html")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(idx)
	})
}
