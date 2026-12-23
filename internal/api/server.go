package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/fabianrwx/cadence/internal/broker"
	"github.com/fabianrwx/cadence/internal/intelligence"
	"github.com/fabianrwx/cadence/internal/mcp"
	"github.com/fabianrwx/cadence/internal/orchestrator"
	"github.com/fabianrwx/cadence/internal/preview"
	"github.com/fabianrwx/cadence/internal/reconciler"
	"github.com/fabianrwx/cadence/internal/runner"
	"github.com/fabianrwx/cadence/internal/service"
	"github.com/fabianrwx/cadence/internal/store"
	"github.com/fabianrwx/cadence/internal/vcs"
	"github.com/fabianrwx/cadence/presets"
)

const sessionCookieName = "cadence_session"

// Server wires Cadence's HTTP API, SSE event stream, MCP server, runner
// controls, merge reconciler, ephemeral preview proxy, and embedded React SPA.
type Server struct {
	svc        *service.Service
	runs       *runner.Manager
	mcpSrv     *mcp.Server
	reconciler *reconciler.Reconciler
	orch       *orchestrator.Orchestrator
	previews   *preview.Manager
	broker     *broker.Broker
	cfg        Config
	localUser  store.User
	spaFS      fs.FS
	loginLimit *loginLimiter
	handler    http.Handler
}

// Config holds HTTP server security and runtime configuration.
// Optional Reconciler / PreviewManager fields can be provided by cmd/cadence
// for lifecycle control; defaults are created automatically if nil.
func NewServer(ctx context.Context, svc *service.Service, spaFS fs.FS, cfg Config) (*Server, error) {
	if cfg.AuthMode == "" {
		cfg.AuthMode = AuthLocal
	}
	if cfg.SessionTTL <= 0 {
		cfg.SessionTTL = 7 * 24 * time.Hour
	}
	runMgr := cfg.Runs
	if runMgr == nil {
		runMgr = runner.NewManager(svc.Store(), svc.Bus(), nil)
	}
	if cfg.Broker != nil {
		runMgr.SetBroker(cfg.Broker)
	}
	rec := cfg.Reconciler
	if rec == nil {
		rec = reconciler.New(svc.Store(), svc.Bus(), nil)
	}
	orch := cfg.Orchestrator
	if orch == nil {
		orch = orchestrator.New(svc.Store(), svc.Bus(), runMgr, nil, "")
	}
	prev := cfg.Previews
	if prev == nil {
		prev = preview.NewManager()
	}

	s := &Server{
		svc:        svc,
		runs:       runMgr,
		mcpSrv:     mcp.NewServer(svc),
		reconciler: rec,
		orch:       orch,
		previews:   prev,
		broker:     cfg.Broker,
		cfg:        cfg,
		spaFS:      spaFS,
		loginLimit: newLoginLimiter(10, time.Minute, cfg.TrustProxy),
	}
	if orch != nil {
		orch.SetEnsureMCPHook(func(hCtx context.Context, projKey string) error {
			return s.ensureProjectMCPConfig(hCtx, projKey, s.cfg.LoopbackBaseURL)
		})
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
	mux.HandleFunc("GET /api/auth/status", s.handleAuthStatus)
	mux.HandleFunc("GET /api/auth/me", s.handleAuthMe)
	mux.HandleFunc("POST /api/auth/setup", s.handleInitialSetup)
	mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/auth/logout", s.handleLogout)
	mux.HandleFunc("GET /api/auth/invites/{token}", s.handleInspectInvite)
	mux.HandleFunc("POST /api/auth/invites/accept", s.handleAcceptInvite)
	// Token-authenticated MCP Streamable HTTP endpoint (never uses session cookies or per-req tx).
	mux.Handle("/mcp", s.mcpSrv)
	if s.broker != nil {
		mux.Handle("/internal/git-credential", s.broker)
	}

	// Protected API routes (deny-by-default in team mode via wrapAPI)
	apiMux := http.NewServeMux()
	apiMux.HandleFunc("GET /api/presets/agents", s.handleListAgentPresets)
	apiMux.HandleFunc("POST /api/auth/password", s.handleChangeOwnPassword)
	apiMux.HandleFunc("GET /api/team/users", s.handleListTeamUsers)
	apiMux.HandleFunc("DELETE /api/team/users/{userId}", s.handleDeleteTeamUser)
	apiMux.HandleFunc("POST /api/team/users/{userId}/password", s.handleAdminResetUserPassword)
	apiMux.HandleFunc("PATCH /api/team/users/{userId}/role", s.handleAdminUpdateUserRole)
	apiMux.HandleFunc("GET /api/team/invites", s.handleListTeamInvites)
	apiMux.HandleFunc("POST /api/team/invites", s.handleCreateTeamInvite)
	apiMux.HandleFunc("DELETE /api/team/invites/{inviteId}", s.handleRevokeTeamInvite)

	apiMux.HandleFunc("GET /api/system/agent-runtimes", s.handleListAgentRuntimes)
	apiMux.HandleFunc("POST /api/system/agent-runtimes/{id}/install", s.handleInstallAgentRuntime)
	apiMux.HandleFunc("DELETE /api/system/agent-runtimes/{id}", s.handleUninstallAgentRuntime)
	apiMux.HandleFunc("POST /api/system/toolchains/{id}/install", s.handleInstallToolchain)
	apiMux.HandleFunc("DELETE /api/system/toolchains/{id}", s.handleUninstallToolchain)
	apiMux.HandleFunc("PUT /api/system/provider-keys/{envVar}", s.handleSetProviderKey)
	apiMux.HandleFunc("DELETE /api/system/provider-keys/{envVar}", s.handleDeleteProviderKey)

	apiMux.HandleFunc("GET /api/projects", s.handleListProjects)
	apiMux.HandleFunc("POST /api/projects", s.handleCreateProject)
	apiMux.HandleFunc("GET /api/projects/{key}", s.handleGetProject)
	apiMux.HandleFunc("PATCH /api/projects/{key}", s.handleUpdateProject)
	apiMux.HandleFunc("DELETE /api/projects/{key}", s.handleDeleteProject)

	apiMux.HandleFunc("GET /api/projects/{key}/events", s.handleSSE)
	apiMux.HandleFunc("GET /api/projects/{key}/dag", s.handleGetDAG)
	apiMux.HandleFunc("GET /api/projects/{key}/worktrees", s.handleListWorktrees)
	apiMux.HandleFunc("GET /api/projects/{key}/audit", s.handleListAudit)
	apiMux.HandleFunc("POST /api/projects/{key}/repo/sync", s.handleSyncProjectRepo)
	apiMux.HandleFunc("POST /api/projects/{key}/github/sync", s.handleSyncProjectGitHub)
	apiMux.HandleFunc("POST /api/projects/{key}/webhook/test", s.handleTestProjectWebhook)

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
	apiMux.HandleFunc("POST /api/projects/{key}/issues/{issueKey}/refine", s.handleRefineIssueSpec)
	apiMux.HandleFunc("GET /api/projects/{key}/issues/{issueKey}/diff", s.handleGetIssueDiff)
	apiMux.HandleFunc("GET /api/projects/{key}/issues/{issueKey}/preview", s.handleGetPreview)
	apiMux.HandleFunc("POST /api/projects/{key}/issues/{issueKey}/preview/start", s.handleStartPreview)
	apiMux.HandleFunc("POST /api/projects/{key}/issues/{issueKey}/preview/stop", s.handleStopPreview)
	apiMux.HandleFunc("GET /api/projects/{key}/issues/{issueKey}/annotations", s.handleListAnnotations)
	apiMux.HandleFunc("POST /api/projects/{key}/issues/{issueKey}/annotations", s.handleCreateAnnotation)
	apiMux.HandleFunc("PATCH /api/projects/{key}/issues/{issueKey}/annotations/{annId}", s.handleResolveAnnotation)
	apiMux.HandleFunc("DELETE /api/projects/{key}/issues/{issueKey}/annotations/{annId}", s.handleDeleteAnnotation)
	apiMux.HandleFunc("GET /api/projects/{key}/runs", s.handleGetMissionControl)
	apiMux.HandleFunc("GET /api/projects/{key}/runs/active", s.handleListActiveRuns)
	apiMux.HandleFunc("GET /api/projects/{key}/runs/{runId}/events", s.handleListRunEvents)
	apiMux.HandleFunc("POST /api/projects/{key}/runs/{runId}/cancel", s.handleCancelRun)
	apiMux.HandleFunc("POST /api/projects/{key}/merge-queue/kick", s.handleKickMergeQueue)
	apiMux.HandleFunc("POST /api/projects/{key}/orchestrator/advance", s.handleAdvanceUnblocked)
	apiMux.HandleFunc("POST /api/projects/{key}/epics/{epicId}/finalize", s.handleFinalizeEpic)
	apiMux.HandleFunc("POST /api/projects/{key}/epics/{epicId}/merge", s.handleMergeEpic)
	apiMux.HandleFunc("POST /api/projects/{key}/epics/{epicId}/decompose", s.handleDecomposeEpic)
	apiMux.HandleFunc("POST /api/projects/{key}/epics/{epicId}/decompose/cancel", s.handleCancelDecomposeEpic)
	apiMux.HandleFunc("GET /api/projects/{key}/epics/decompose-runs", s.handleListDecomposeRuns)
	apiMux.HandleFunc("GET /api/projects/{key}/architect", s.handleGetArchitectState)
	apiMux.HandleFunc("POST /api/projects/{key}/architect/messages", s.handleSendArchitectMessage)
	apiMux.HandleFunc("POST /api/projects/{key}/architect/cancel", s.handleCancelArchitectTurn)
	apiMux.HandleFunc("DELETE /api/projects/{key}/architect", s.handleClearArchitectThread)
	apiMux.HandleFunc("GET /api/projects/{key}/outcomes", s.handleListOutcomes)
	apiMux.HandleFunc("GET /api/projects/{key}/insights", s.handleGetInsights)
	apiMux.HandleFunc("GET /api/projects/{key}/memories", s.handleListMemories)
	apiMux.HandleFunc("POST /api/projects/{key}/memories", s.handleCreateMemory)
	apiMux.HandleFunc("PATCH /api/projects/{key}/memories/{memId}", s.handleUpdateMemory)
	apiMux.HandleFunc("POST /api/projects/{key}/mcp/token", s.handleRotateMCPToken)

	apiMux.HandleFunc("GET /api/projects/{key}/agents", s.handleListAgents)
	apiMux.HandleFunc("POST /api/projects/{key}/agents", s.handleCreateAgent)
	apiMux.HandleFunc("POST /api/projects/{key}/agents/switch-provider", s.handleBulkSwitchAgentProvider)
	apiMux.HandleFunc("PATCH /api/projects/{key}/agents/{agentId}", s.handleUpdateAgent)
	apiMux.HandleFunc("DELETE /api/projects/{key}/agents/{agentId}", s.handleDeleteAgent)

	mux.Handle("/api/", s.requireAuth(apiMux))
	mux.Handle("/previews/", s.requireAuth(http.HandlerFunc(s.handlePreviewProxy)))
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

func (s *Server) setSessionCookie(w http.ResponseWriter, rawToken string) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    rawToken,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(s.cfg.SessionTTL.Seconds()),
	})
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	setupRequired := false
	if s.cfg.AuthMode == AuthTeam {
		if req, err := s.svc.SetupRequired(r.Context()); err == nil {
			setupRequired = req
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"auth_mode":      s.cfg.AuthMode,
		"setup_required": setupRequired,
	})
}

func (s *Server) handleAuthMe(w http.ResponseWriter, r *http.Request) {
	if s.cfg.AuthMode == AuthLocal {
		writeJSON(w, http.StatusOK, map[string]any{
			"auth_mode":          AuthLocal,
			"user":               s.localUser,
			"repos_dir":          s.svc.ReposDir(),
			"managed_repos_only": s.svc.ManagedReposOnly(),
		})
		return
	}
	c, err := r.Cookie(sessionCookieName)
	if err != nil || c.Value == "" {
		setupRequired, _ := s.svc.SetupRequired(r.Context())
		writeJSON(w, http.StatusUnauthorized, map[string]any{
			"error":          "not signed in",
			"auth_mode":      AuthTeam,
			"setup_required": setupRequired,
		})
		return
	}
	u, err := s.svc.ValidateSession(r.Context(), c.Value)
	if err != nil {
		setupRequired, _ := s.svc.SetupRequired(r.Context())
		writeJSON(w, http.StatusUnauthorized, map[string]any{
			"error":          "invalid or expired session",
			"auth_mode":      AuthTeam,
			"setup_required": setupRequired,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"auth_mode":          AuthTeam,
		"user":               u,
		"repos_dir":          s.svc.ReposDir(),
		"managed_repos_only": s.svc.ManagedReposOnly(),
	})
}

func (s *Server) handleInitialSetup(w http.ResponseWriter, r *http.Request) {
	if s.cfg.AuthMode != AuthTeam {
		writeError(w, http.StatusForbidden, "initial setup is only available in team mode")
		return
	}
	if !verifySameOrigin(r) {
		writeError(w, http.StatusForbidden, "cross-origin request rejected")
		return
	}
	if !s.loginLimit.Allow(r) {
		writeError(w, http.StatusTooManyRequests, "too many setup attempts; try again shortly")
		return
	}
	var req struct {
		SetupToken  string `json:"setup_token"`
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
		Email       string `json:"email"`
		Password    string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	u, rawToken, err := s.svc.CompleteInitialSetup(r.Context(), req.SetupToken, req.Username, req.DisplayName, req.Email, req.Password, s.cfg.SessionTTL)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	s.setSessionCookie(w, rawToken)
	writeJSON(w, http.StatusCreated, map[string]any{"user": u})
}

func (s *Server) handleInspectInvite(w http.ResponseWriter, r *http.Request) {
	if s.cfg.AuthMode != AuthTeam {
		writeError(w, http.StatusNotFound, "invites are only available in team mode")
		return
	}
	if !s.loginLimit.Allow(r) {
		writeError(w, http.StatusTooManyRequests, "too many requests; try again shortly")
		return
	}
	inv, err := s.svc.InspectInvite(r.Context(), r.PathValue("token"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"email":      inv.Email,
		"role":       inv.Role,
		"expires_at": inv.ExpiresAt,
	})
}

func (s *Server) handleAcceptInvite(w http.ResponseWriter, r *http.Request) {
	if s.cfg.AuthMode != AuthTeam {
		writeError(w, http.StatusForbidden, "invites are only available in team mode")
		return
	}
	if !verifySameOrigin(r) {
		writeError(w, http.StatusForbidden, "cross-origin request rejected")
		return
	}
	if !s.loginLimit.Allow(r) {
		writeError(w, http.StatusTooManyRequests, "too many attempts; try again shortly")
		return
	}
	var req struct {
		Token       string `json:"token"`
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
		Email       string `json:"email"`
		Password    string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	u, rawToken, err := s.svc.AcceptInvite(r.Context(), req.Token, req.Username, req.DisplayName, req.Email, req.Password, s.cfg.SessionTTL)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	s.setSessionCookie(w, rawToken)
	writeJSON(w, http.StatusCreated, map[string]any{"user": u})
}

func (s *Server) handleListTeamUsers(w http.ResponseWriter, r *http.Request) {
	actor, _ := r.Context().Value(userCtxKey).(store.User)
	users, err := s.svc.ListUsers(r.Context(), actor)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, users)
}

func (s *Server) requireAdminInTeamMode(w http.ResponseWriter, r *http.Request, reason string) bool {
	if s.cfg.AuthMode != AuthTeam {
		return true
	}
	u, ok := currentUser(r.Context())
	if !ok || u.Role != "admin" {
		writeError(w, http.StatusForbidden, reason)
		return false
	}
	return true
}

func (s *Server) handleChangeOwnPassword(w http.ResponseWriter, r *http.Request) {
	actor, ok := currentUser(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	var currentToken string
	if c, err := r.Cookie(sessionCookieName); err == nil {
		currentToken = c.Value
	}
	if err := s.svc.ChangeOwnPassword(r.Context(), actor, req.CurrentPassword, req.NewPassword, currentToken); err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAdminResetUserPassword(w http.ResponseWriter, r *http.Request) {
	actor, _ := currentUser(r.Context())
	var req struct {
		NewPassword string `json:"new_password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := s.svc.AdminResetUserPassword(r.Context(), actor, r.PathValue("userId"), req.NewPassword); err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAdminUpdateUserRole(w http.ResponseWriter, r *http.Request) {
	actor, _ := currentUser(r.Context())
	var req struct {
		Role string `json:"role"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	updated, err := s.svc.AdminUpdateUserRole(r.Context(), actor, r.PathValue("userId"), req.Role)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteTeamUser(w http.ResponseWriter, r *http.Request) {
	actor, _ := r.Context().Value(userCtxKey).(store.User)
	if err := s.svc.DeleteUser(r.Context(), actor, r.PathValue("userId")); err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *Server) handleListTeamInvites(w http.ResponseWriter, r *http.Request) {
	actor, _ := r.Context().Value(userCtxKey).(store.User)
	invites, err := s.svc.ListInvites(r.Context(), actor)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, invites)
}

func (s *Server) handleCreateTeamInvite(w http.ResponseWriter, r *http.Request) {
	actor, _ := r.Context().Value(userCtxKey).(store.User)
	var req struct {
		Email        string `json:"email"`
		Role         string `json:"role"`
		ExpiresHours int    `json:"expires_hours"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	ttl := 72 * time.Hour
	if req.ExpiresHours > 0 {
		ttl = time.Duration(req.ExpiresHours) * time.Hour
	}
	inv, rawToken, err := s.svc.CreateInvite(r.Context(), actor, req.Email, req.Role, ttl)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"invite":      inv,
		"token":       rawToken,
		"invite_path": "/invite/" + rawToken,
	})
}

func (s *Server) handleRevokeTeamInvite(w http.ResponseWriter, r *http.Request) {
	actor, _ := r.Context().Value(userCtxKey).(store.User)
	if err := s.svc.RevokeInvite(r.Context(), actor, r.PathValue("inviteId")); err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *Server) handleListAgentRuntimes(w http.ResponseWriter, r *http.Request) {
	actor, _ := r.Context().Value(userCtxKey).(store.User)
	report, err := s.svc.ListAgentRuntimes(r.Context(), actor)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) handleInstallAgentRuntime(w http.ResponseWriter, r *http.Request) {
	actor, _ := r.Context().Value(userCtxKey).(store.User)
	status, err := s.svc.InstallAgentRuntime(r.Context(), actor, r.PathValue("id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleUninstallAgentRuntime(w http.ResponseWriter, r *http.Request) {
	actor, _ := r.Context().Value(userCtxKey).(store.User)
	status, err := s.svc.UninstallAgentRuntime(r.Context(), actor, r.PathValue("id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleInstallToolchain(w http.ResponseWriter, r *http.Request) {
	actor, _ := r.Context().Value(userCtxKey).(store.User)
	var req struct {
		Version string `json:"version"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(r, &req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid json")
			return
		}
	}
	status, err := s.svc.InstallLanguageToolchain(r.Context(), actor, r.PathValue("id"), req.Version)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleUninstallToolchain(w http.ResponseWriter, r *http.Request) {
	actor, _ := r.Context().Value(userCtxKey).(store.User)
	status, err := s.svc.UninstallLanguageToolchain(r.Context(), actor, r.PathValue("id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleSetProviderKey(w http.ResponseWriter, r *http.Request) {
	actor, _ := r.Context().Value(userCtxKey).(store.User)
	var req struct {
		Value string `json:"value"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	status, err := s.svc.SetProviderKey(r.Context(), actor, r.PathValue("envVar"), req.Value)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleDeleteProviderKey(w http.ResponseWriter, r *http.Request) {
	actor, _ := r.Context().Value(userCtxKey).(store.User)
	if err := s.svc.DeleteProviderKey(r.Context(), actor, r.PathValue("envVar")); err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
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
	s.setSessionCookie(w, rawToken)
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
	if !s.requireAdminInTeamMode(w, r, "admin role required to create projects in team mode") {
		return
	}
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
	if proj.RootDir != "" {
		_ = s.ensureProjectMCPConfig(r.Context(), proj.Key, s.loopbackBaseURL(r))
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
	sensitiveChange := in.RootDir != nil || in.TestCommand != nil || in.PreviewCommand != nil ||
		in.RepoURL != nil || in.GitUsername != nil || in.GitToken != nil || in.AllowedHosts != nil ||
		in.WebhookURL != nil || in.WebhookSecret != nil || in.WebhookEvents != nil
	if sensitiveChange && !s.requireAdminInTeamMode(w, r, "admin role required to modify repository, credential, or command settings") {
		return
	}
	proj, err := s.svc.UpdateProject(r.Context(), r.PathValue("key"), in)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, proj)
}

func (s *Server) handleSyncProjectRepo(w http.ResponseWriter, r *http.Request) {
	actor := "local"
	if u, ok := r.Context().Value(userCtxKey).(store.User); ok && u.Username != "" {
		actor = u.Username
	}
	res, err := s.svc.SyncProjectRepo(r.Context(), r.PathValue("key"), actor)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleSyncProjectGitHub(w http.ResponseWriter, r *http.Request) {
	actor := "local"
	if u, ok := currentUser(r.Context()); ok && u.Username != "" {
		actor = u.Username
	}
	res, err := s.svc.SyncProjectGitHub(r.Context(), r.PathValue("key"), actor)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleTestProjectWebhook(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdminInTeamMode(w, r, "admin role required to test project webhooks") {
		return
	}
	actor := "local"
	if u, ok := currentUser(r.Context()); ok && u.Username != "" {
		actor = u.Username
	}
	res, err := s.svc.TestProjectWebhook(r.Context(), r.PathValue("key"), actor)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdminInTeamMode(w, r, "admin role required to delete projects") {
		return
	}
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
		writeJSON(w, http.StatusOK, map[string]any{"diff": "", "files": []vcs.DiffFile{}, "target": proj.DefaultBranch, "available": false})
		return
	}
	// Diff epic stories against their epic integration branch (fixing Shepherd v1's main-diff leak).
	target := proj.DefaultBranch
	if iss.EpicID != "" {
		if epics, err := s.svc.Store().ListEpics(r.Context(), proj.ID, proj.Key); err == nil {
			for _, ep := range epics {
				if ep.ID == iss.EpicID && ep.IntegrationBranch != "" {
					if _, refErr := vcs.RunGit(r.Context(), proj.RootDir, "rev-parse", "--verify", "refs/heads/"+ep.IntegrationBranch); refErr == nil {
						target = ep.IntegrationBranch
					}
					break
				}
			}
		}
	}
	diff, err := vcs.DiffBranch(r.Context(), proj.RootDir, iss.BranchName, target)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"diff": "", "files": []vcs.DiffFile{}, "target": target, "available": false, "reason": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"diff":      diff,
		"files":     vcs.ParseUnifiedDiff(diff),
		"target":    target,
		"available": true,
	})
}

func (s *Server) handlePreviewProxy(w http.ResponseWriter, r *http.Request) {
	trimmed := strings.TrimPrefix(r.URL.Path, "/previews/")
	issueKey, _, _ := strings.Cut(trimmed, "/")
	if issueKey == "" {
		http.NotFound(w, r)
		return
	}
	s.previews.ServeProxy(w, r, issueKey)
}

func (s *Server) handleGetPreview(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.previews.Get(r.PathValue("issueKey"))
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"status": "stopped"})
		return
	}
	writeJSON(w, http.StatusOK, inst)
}

func (s *Server) handleStartPreview(w http.ResponseWriter, r *http.Request) {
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
	workDir := iss.WorktreePath
	if workDir != "" {
		if _, statErr := os.Stat(workDir); statErr != nil {
			workDir = ""
		}
	}
	if workDir == "" {
		workDir = proj.RootDir
	}
	inst, err := s.previews.Start(r.Context(), iss.Key, workDir, proj.PreviewCommand)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, inst)
}

func (s *Server) handleStopPreview(w http.ResponseWriter, r *http.Request) {
	_ = s.previews.Stop(r.PathValue("issueKey"))
	writeJSON(w, http.StatusOK, map[string]string{"status": "stopped"})
}

func (s *Server) handleListAnnotations(w http.ResponseWriter, r *http.Request) {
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
	list, err := s.svc.Store().ListPreviewAnnotations(r.Context(), iss.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateAnnotation(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r.Context())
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
	var req struct {
		Viewport string  `json:"viewport"`
		XPct     float64 `json:"x_pct"`
		YPct     float64 `json:"y_pct"`
		URLPath  string  `json:"url_path"`
		Selector string  `json:"selector"`
		Note     string  `json:"note"`
	}
	if err := decodeJSON(r, &req); err != nil || strings.TrimSpace(req.Note) == "" {
		writeError(w, http.StatusBadRequest, "annotation note is required")
		return
	}
	ann, err := s.svc.Store().CreatePreviewAnnotation(r.Context(), store.PreviewAnnotation{
		ID:           uuid.NewString(),
		ProjectID:    proj.ID,
		IssueID:      iss.ID,
		AuthorUserID: u.ID,
		Viewport:     req.Viewport,
		XPct:         req.XPct,
		YPct:         req.YPct,
		URLPath:      req.URLPath,
		Selector:     strings.TrimSpace(req.Selector),
		Note:         strings.TrimSpace(req.Note),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, ann)
}

func (s *Server) handleResolveAnnotation(w http.ResponseWriter, r *http.Request) {
	proj, err := s.svc.Store().GetProjectByKeyOrID(r.Context(), r.PathValue("key"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	var req struct {
		Resolved bool `json:"resolved"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := s.svc.Store().SetPreviewAnnotationResolved(r.Context(), proj.ID, r.PathValue("annId"), req.Resolved); err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"resolved": req.Resolved})
}

func (s *Server) handleDeleteAnnotation(w http.ResponseWriter, r *http.Request) {
	proj, err := s.svc.Store().GetProjectByKeyOrID(r.Context(), r.PathValue("key"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	if err := s.svc.Store().DeletePreviewAnnotation(r.Context(), proj.ID, r.PathValue("annId")); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *Server) handleKickMergeQueue(w http.ResponseWriter, r *http.Request) {
	proj, err := s.svc.Store().GetProjectByKeyOrID(r.Context(), r.PathValue("key"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	s.reconciler.Kick(proj.ID)
	writeJSON(w, http.StatusAccepted, map[string]bool{"kicked": true})
}

func (s *Server) handleGetMissionControl(w http.ResponseWriter, r *http.Request) {
	snap, err := s.svc.GetMissionControl(r.Context(), r.PathValue("key"), 40)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleListActiveRuns(w http.ResponseWriter, r *http.Request) {
	proj, err := s.svc.Store().GetProjectByKeyOrID(r.Context(), r.PathValue("key"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	list, err := s.svc.Store().ListRunningAgentRuns(r.Context(), proj.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleAdvanceUnblocked(w http.ResponseWriter, r *http.Request) {
	proj, err := s.svc.Store().GetProjectByKeyOrID(r.Context(), r.PathValue("key"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	count := s.orch.AdvanceUnblockedIssues(r.Context(), proj.ID)
	writeJSON(w, http.StatusOK, map[string]int{"dispatched": count})
}

func (s *Server) handleDecomposeEpic(w http.ResponseWriter, r *http.Request) {
	agentName, err := s.orch.DecomposeEpic(r.Context(), r.PathValue("key"), r.PathValue("epicId"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "decomposing", "agent": agentName})
}

func (s *Server) handleCancelDecomposeEpic(w http.ResponseWriter, r *http.Request) {
	if err := s.orch.CancelEpicDecompose(r.PathValue("epicId")); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"canceled": true})
}

func (s *Server) handleListDecomposeRuns(w http.ResponseWriter, r *http.Request) {
	proj, err := s.svc.Store().GetProjectByKeyOrID(r.Context(), r.PathValue("key"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.orch.ListEpicDecomposeRuns(proj.ID))
}

func (s *Server) handleGetArchitectState(w http.ResponseWriter, r *http.Request) {
	state, err := s.orch.GetArchitectState(r.Context(), r.PathValue("key"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, state)
}

func (s *Server) handleSendArchitectMessage(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r.Context())
	var req struct {
		Content string `json:"content"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	author := u.DisplayName
	if author == "" {
		author = u.Username
	}
	msg, err := s.orch.SendArchitectMessage(r.Context(), r.PathValue("key"), author, req.Content)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeError(w, http.StatusConflict, "Lead Architect is already responding — wait or stop the current turn first")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, msg)
}

func (s *Server) handleCancelArchitectTurn(w http.ResponseWriter, r *http.Request) {
	if err := s.orch.CancelArchitectTurn(r.Context(), r.PathValue("key")); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"canceled": true})
}

func (s *Server) handleClearArchitectThread(w http.ResponseWriter, r *http.Request) {
	if err := s.orch.ClearArchitectThread(r.Context(), r.PathValue("key")); err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"cleared": true})
}

func (s *Server) handleFinalizeEpic(w http.ResponseWriter, r *http.Request) {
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
	issues, _ := s.svc.Store().ListIssues(r.Context(), proj.ID)
	if err := s.reconciler.FinalizeEpic(r.Context(), proj, *target, issues); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	// Reload updated epic to return PR metadata cleanly.
	updatedEp := *target
	if fresh, err := s.svc.Store().ListEpics(r.Context(), proj.ID, proj.Key); err == nil {
		for _, fe := range fresh {
			if fe.ID == target.ID {
				updatedEp = fe
				break
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"status":    updatedEp.Status,
		"pr_url":    updatedEp.PRURL,
		"pr_number": updatedEp.PRNumber,
		"pr_state":  updatedEp.PRState,
	})
}

func (s *Server) handleMergeEpic(w http.ResponseWriter, r *http.Request) {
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
	mergedSHA, err := s.reconciler.MergeEpicToDefault(r.Context(), proj, *target)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	branch := proj.DefaultBranch
	if branch == "" {
		branch = "main"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"merged_sha":     mergedSHA,
		"default_branch": branch,
	})
}

func (s *Server) handleListOutcomes(w http.ResponseWriter, r *http.Request) {
	proj, err := s.svc.Store().GetProjectByKeyOrID(r.Context(), r.PathValue("key"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	list, err := s.svc.Store().ListStoryOutcomes(r.Context(), proj.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleGetInsights(w http.ResponseWriter, r *http.Request) {
	proj, err := s.svc.Store().GetProjectByKeyOrID(r.Context(), r.PathValue("key"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	outcomes, err := s.svc.Store().ListStoryOutcomes(r.Context(), proj.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	memories, err := s.svc.Store().ListEffectiveMemories(r.Context(), proj.ID, 50)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"report":   intelligence.BuildReport(outcomes),
		"memories": memories,
	})
}

func (s *Server) handleListMemories(w http.ResponseWriter, r *http.Request) {
	proj, err := s.svc.Store().GetProjectByKeyOrID(r.Context(), r.PathValue("key"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	memories, err := s.svc.Store().ListEffectiveMemories(r.Context(), proj.ID, 50)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, memories)
}

func (s *Server) handleCreateMemory(w http.ResponseWriter, r *http.Request) {
	proj, err := s.svc.Store().GetProjectByKeyOrID(r.Context(), r.PathValue("key"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	var req struct {
		Category      string `json:"category"`
		FilePattern   string `json:"file_pattern"`
		ErrorEvidence string `json:"error_evidence"`
		Lesson        string `json:"lesson"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	mem, err := intelligence.RecordFailureLesson(r.Context(), s.svc.Store(), proj.ID, "", "manual", req.Category, req.FilePattern, req.ErrorEvidence, req.Lesson)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, mem)
}

func (s *Server) handleUpdateMemory(w http.ResponseWriter, r *http.Request) {
	memID := r.PathValue("memId")
	var req struct {
		Effective     *bool `json:"effective"`
		PromoteGlobal bool  `json:"promote_global"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if req.PromoteGlobal {
		if err := s.svc.Store().PromoteMemoryToGlobal(r.Context(), memID); err != nil {
			writeServiceError(w, err)
			return
		}
	}
	if req.Effective != nil {
		if err := s.svc.Store().SetMemoryEffective(r.Context(), memID, *req.Effective); err != nil {
			writeServiceError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleListRunEvents(w http.ResponseWriter, r *http.Request) {
	events, err := s.svc.Store().ListRunEvents(r.Context(), r.PathValue("runId"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, events)
}

func (s *Server) loopbackBaseURL(r *http.Request) string {
	if u := strings.TrimRight(strings.TrimSpace(s.cfg.LoopbackBaseURL), "/"); u != "" {
		return u
	}
	if r != nil && r.Host != "" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		return fmt.Sprintf("%s://%s", scheme, r.Host)
	}
	return ""
}

func (s *Server) publicBaseURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	} else if s.cfg.TrustProxy {
		if xf := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]); strings.EqualFold(xf, "https") {
			scheme = "https"
		}
	}
	return fmt.Sprintf("%s://%s", scheme, r.Host)
}

func (s *Server) isolatedMCPDir() string {
	if td := strings.TrimSpace(s.svc.ToolsDir()); td != "" {
		return filepath.Join(filepath.Dir(td), "mcp")
	}
	return filepath.Join(os.TempDir(), "cadence-mcp")
}

// ensureProjectMCPConfig auto-provisions the initial project MCP token and
// Cadence MCP configs (isolated outside the repo so tracked .mcp.json files
// are never dirtied, plus <RootDir>/.mcp.json when untracked).
func (s *Server) ensureProjectMCPConfig(ctx context.Context, projKey, baseURL string) error {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		return nil
	}
	proj, err := s.svc.Store().GetProjectByKeyOrID(ctx, projKey)
	if err != nil || strings.TrimSpace(proj.RootDir) == "" {
		return err
	}
	if info, statErr := os.Stat(proj.RootDir); statErr != nil || !info.IsDir() {
		return nil
	}
	isoPath := mcp.IsolatedMCPConfigPath(s.isolatedMCPDir(), proj.Key)
	if isoPath != "" {
		if raw, readErr := os.ReadFile(isoPath); readErr == nil && mcp.HasCadenceServer(raw) {
			return nil
		}
	}
	if raw, readErr := os.ReadFile(filepath.Join(proj.RootDir, ".mcp.json")); readErr == nil && mcp.HasCadenceServer(raw) {
		return nil
	}
	rawTok, err := s.svc.RotateProjectAPIToken(ctx, proj.Key)
	if err != nil {
		return err
	}
	_, _ = mcp.WriteIsolatedCadenceMCPConfig(s.isolatedMCPDir(), proj.Key, baseURL+"/mcp", rawTok)
	return mcp.ReconcileProjectMCPConfig(ctx, proj.RootDir, baseURL, rawTok)
}

func (s *Server) handleDispatchIssue(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AgentID    string `json:"agent_id"`
		Kind       string `json:"kind"`
		Prompt     string `json:"prompt"`
		ResumeLast bool   `json:"resume_last"`
	}
	_ = decodeJSON(r, &req)
	baseURL := s.loopbackBaseURL(r)
	_ = s.ensureProjectMCPConfig(r.Context(), r.PathValue("key"), baseURL)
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

func (s *Server) handleRefineIssueSpec(w http.ResponseWriter, r *http.Request) {
	agentName, err := s.orch.RefineIssueSpec(r.Context(), r.PathValue("key"), r.PathValue("issueKey"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "refining", "agent": agentName})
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
	internalURL := s.loopbackBaseURL(r)
	publicURL := s.publicBaseURL(r)
	reconciled := false
	if _, isoErr := mcp.WriteIsolatedCadenceMCPConfig(s.isolatedMCPDir(), proj.Key, internalURL+"/mcp", rawTok); isoErr == nil {
		reconciled = true
	}
	if proj.RootDir != "" {
		if err := mcp.ReconcileProjectMCPConfig(r.Context(), proj.RootDir, internalURL, rawTok); err == nil {
			reconciled = true
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"token":            rawTok,
		"endpoint":         publicURL + "/mcp",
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
	if !s.requireAdminInTeamMode(w, r, "admin role required to create agents") {
		return
	}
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
	if !s.requireAdminInTeamMode(w, r, "admin role required to modify agents") {
		return
	}
	var in service.UpdateAgentInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	updated, err := s.svc.UpdateAgent(r.Context(), r.PathValue("key"), r.PathValue("agentId"), in)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleBulkSwitchAgentProvider(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdminInTeamMode(w, r, "admin role required to switch agent providers") {
		return
	}
	var req struct {
		Provider string `json:"provider"`
		Model    string `json:"model"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	count, err := s.svc.BulkSwitchAgentProvider(r.Context(), r.PathValue("key"), req.Provider, req.Model)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"updated": count, "provider": req.Provider})
}

func (s *Server) handleDeleteAgent(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdminInTeamMode(w, r, "admin role required to remove agents") {
		return
	}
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
	case errors.Is(err, service.ErrGitOperation):
		writeError(w, http.StatusUnprocessableEntity, err.Error())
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
