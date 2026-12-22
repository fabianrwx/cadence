// Command cadence runs the Cadence Enterprise Jira-style Agentic Software Factory.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/fabianrwx/cadence/internal/api"
	"github.com/fabianrwx/cadence/internal/broker"
	"github.com/fabianrwx/cadence/internal/domain"
	"github.com/fabianrwx/cadence/internal/events"
	"github.com/fabianrwx/cadence/internal/hostallow"
	"github.com/fabianrwx/cadence/internal/mcp"
	"github.com/fabianrwx/cadence/internal/notify"
	"github.com/fabianrwx/cadence/internal/orchestrator"
	"github.com/fabianrwx/cadence/internal/preview"
	"github.com/fabianrwx/cadence/internal/reconciler"
	"github.com/fabianrwx/cadence/internal/runner"
	"github.com/fabianrwx/cadence/internal/secret"
	"github.com/fabianrwx/cadence/internal/service"
	"github.com/fabianrwx/cadence/internal/store"
	"github.com/fabianrwx/cadence/web"
)

var version = "dev"

func main() {
	if len(os.Args) < 2 {
		if err := runServe(nil); err != nil {
			log.Fatal(err)
		}
		return
	}

	switch os.Args[1] {
	case "version", "--version", "-v":
		fmt.Printf("cadence %s\n", version)
	case "serve":
		if err := runServe(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
	case "init-user":
		if err := runInitUser(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
	case "backup":
		if err := runBackup(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
	case "mcp":
		if err := runMCPProxy(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
	case "git-credential":
		if err := runGitCredential(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
	case "rotate-key":
		if err := runRotateKey(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
	case "self-test":
		if err := runSelfTest(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
	default:
		fmt.Fprintf(os.Stderr, "usage: cadence <serve|init-user|backup|mcp|git-credential|rotate-key|self-test|version> [flags]\n")
		os.Exit(2)
	}
}

func defaultDataDir() string {
	if env := os.Getenv("CADENCE_DATA_DIR"); env != "" {
		return env
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".config", "cadence")
	}
	return ".cadence"
}

func defaultAddr() string {
	if env := strings.TrimSpace(os.Getenv("CADENCE_ADDR")); env != "" {
		return env
	}
	if port := strings.TrimSpace(os.Getenv("PORT")); port != "" {
		return "0.0.0.0:" + port
	}
	return "127.0.0.1:8080"
}

func defaultAuthMode() string {
	if env := strings.TrimSpace(os.Getenv("CADENCE_AUTH_MODE")); env != "" {
		return env
	}
	return "local"
}

func defaultCookieSecure() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("CADENCE_COOKIE_SECURE"))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func defaultTrustProxy() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("CADENCE_TRUST_PROXY"))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// configureManagedToolchainEnv ensures mise shims and managed CLI bin dirs are
// on the daemon PATH (and MISE_* env vars default into <data-dir>/mise) so both
// Pre-QA/merge test gates and agent subprocesses see toolchains installed at
// runtime without a restart.
func configureManagedToolchainEnv(dataDir, toolsDir, miseDir string) {
	setIfUnset := func(k, v string) {
		if strings.TrimSpace(os.Getenv(k)) == "" && v != "" {
			_ = os.Setenv(k, v)
		}
	}
	setIfUnset("MISE_DATA_DIR", miseDir)
	setIfUnset("MISE_CONFIG_DIR", filepath.Join(miseDir, "config"))
	setIfUnset("MISE_STATE_DIR", filepath.Join(miseDir, "state"))
	setIfUnset("MISE_CACHE_DIR", filepath.Join(dataDir, "cache", "mise"))
	setIfUnset("MISE_YES", "1")

	prependDirs := []string{
		filepath.Join(miseDir, "shims"),
		filepath.Join(toolsDir, "node_modules", ".bin"),
	}
	cur := os.Getenv("PATH")
	existing := make(map[string]bool)
	for _, p := range filepath.SplitList(cur) {
		existing[p] = true
	}
	var toAdd []string
	for _, d := range prependDirs {
		if d != "" && !existing[d] {
			toAdd = append(toAdd, d)
		}
	}
	if len(toAdd) > 0 {
		sep := string(os.PathListSeparator)
		if cur != "" {
			_ = os.Setenv("PATH", strings.Join(toAdd, sep)+sep+cur)
		} else {
			_ = os.Setenv("PATH", strings.Join(toAdd, sep))
		}
	}
}

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", defaultAddr(), "HTTP listen address (or CADENCE_ADDR / PORT env var)")
	dataDir := fs.String("data-dir", defaultDataDir(), "Data directory for SQLite DB and credential.key")
	authMode := fs.String("auth", defaultAuthMode(), "Auth mode: local (single-user localhost) or team (multi-user sessions)")
	cookieSecure := fs.Bool("cookie-secure", defaultCookieSecure(), "Set Secure flag on session cookies (enable behind HTTPS)")
	trustProxy := fs.Bool("trust-proxy", defaultTrustProxy(), "Trust X-Forwarded-For / CF-Connecting-IP headers for per-IP rate limiting (enable behind reverse proxy)")
	seedDemo := fs.Bool("seed", false, "Seed a sample Enterprise project with epics, issues, and agents if empty")
	if err := fs.Parse(args); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, filepath.Join(*dataDir, "cadence.db"))
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	// Clean expired sessions on boot.
	_ = st.PruneExpiredSessions(ctx)

	encKey, err := secret.LoadOrCreateKey(*dataDir)
	if err != nil {
		return err
	}

	bus := events.NewBus()
	toolsDir := filepath.Join(*dataDir, "tools")
	miseDir := filepath.Join(*dataDir, "mise")
	configureManagedToolchainEnv(*dataDir, toolsDir, miseDir)
	svc := service.New(st, bus, encKey)
	svc.SetReposDir(filepath.Join(*dataDir, "repos"))
	svc.SetToolsDir(toolsDir)
	svc.SetMiseDir(miseDir)
	svc.SetManagedReposOnly(*authMode == "team")
	if ghAPI := strings.TrimSpace(os.Getenv("CADENCE_GITHUB_API_URL")); ghAPI != "" {
		svc.SetGitHubBaseURL(ghAPI)
	}

	// Periodic background bidirectional GitHub sync for projects that enable it.
	go func() {
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				projs, err := st.ListProjects(ctx)
				if err != nil {
					continue
				}
				for _, p := range projs {
					if !p.GitHubSyncEnabled || !p.HasGitCredential || p.RepoURL == "" {
						continue
					}
					if _, err := svc.SyncProjectGitHub(ctx, p.Key, "github-sync-worker"); err != nil {
						log.Printf("github sync %s warning: %v", p.Key, err)
					}
				}
			}
		}
	}()
	if *authMode == "team" {
		setupToken, needed, err := svc.EnsureSetupToken(ctx)
		if err != nil {
			return fmt.Errorf("init setup token: %w", err)
		}
		if needed {
			log.Printf("================================================================")
			log.Printf("Cadence first-run admin setup required (no users exist yet).")
			log.Printf("One-time admin setup token: %s", setupToken)
			log.Printf("Open Cadence in your browser and paste this token to create your")
			log.Printf("initial admin account. This token is invalidated after one use.")
			log.Printf("================================================================")
		}
	}
	if *seedDemo {
		if err := seedSampleProject(ctx, svc, *authMode == "local"); err != nil {
			log.Printf("seed warning: %v", err)
		}
	}

	rec := reconciler.New(st, bus, encKey)
	rec.Start(ctx)
	notifier := notify.NewDispatcher(st, bus, encKey)
	notifier.Start(ctx)
	prevMgr := preview.NewManager()
	defer prevMgr.Shutdown()

	credBroker := broker.New(
		&storeCredResolver{st: st, encKey: encKey},
		func(aCtx context.Context, r broker.AuditRecord) {
			_ = st.RecordAuditEvent(aCtx, store.AuditEvent{
				ID:        uuid.NewString(),
				ProjectID: r.ProjectID,
				ActorType: "agent",
				ActorID:   r.ActorID,
				Action:    "git_credential_serve",
				Host:      r.Host,
				Result:    r.Result,
				Reason:    r.Reason,
			})
		},
	)
	credBroker.StartCleanup(ctx, 2*time.Minute)

	runMgr := runner.NewManager(st, bus, nil)
	runMgr.SetBroker(credBroker)
	runMgr.SetToolsDir(toolsDir)
	runMgr.SetMiseDir(miseDir)
	runMgr.SetEncryptionKey(encKey)
	defer runMgr.CancelAll()

	baseURL := "http://" + *addr
	if strings.HasPrefix(*addr, ":") {
		baseURL = "http://127.0.0.1" + *addr
	} else if strings.HasPrefix(*addr, "0.0.0.0:") {
		baseURL = "http://127.0.0.1:" + strings.TrimPrefix(*addr, "0.0.0.0:")
	}
	orch := orchestrator.New(st, bus, runMgr, nil, baseURL)
	orch.Start(ctx)

	spaFS, err := web.DistFS()
	if err != nil {
		return err
	}
	srv, err := api.NewServer(ctx, svc, spaFS, api.Config{
		AuthMode:        api.AuthMode(*authMode),
		CookieSecure:    *cookieSecure,
		TrustProxy:      *trustProxy,
		LoopbackBaseURL: baseURL,
		Runs:            runMgr,
		Reconciler:      rec,
		Orchestrator:    orch,
		Previews:     prevMgr,
		Broker:       credBroker,
	})
	if err != nil {
		return err
	}

	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutCtx)
	}()

	log.Printf("Cadence listening on http://%s (auth=%s, data=%s)", *addr, *authMode, *dataDir)
	if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

func runInitUser(args []string) error {
	fs := flag.NewFlagSet("init-user", flag.ExitOnError)
	dataDir := fs.String("data-dir", defaultDataDir(), "Data directory")
	username := fs.String("username", "", "Admin username")
	displayName := fs.String("name", "", "Display name")
	email := fs.String("email", "", "Email")
	password := fs.String("password", "", "Password (min 8 chars)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(*dataDir, "cadence.db"))
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	svc := service.New(st, nil, nil)
	u, err := svc.RegisterUser(ctx, *username, *displayName, *email, *password, "admin")
	if err != nil {
		return err
	}
	fmt.Printf("Created admin user %q (%s)\n", u.Username, u.ID)
	return nil
}

func runBackup(args []string) error {
	fs := flag.NewFlagSet("backup", flag.ExitOnError)
	dataDir := fs.String("data-dir", defaultDataDir(), "Data directory")
	outPath := fs.String("out", "", "Destination SQLite backup file path")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*outPath) == "" {
		return fmt.Errorf("--out is required")
	}
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(*dataDir, "cadence.db"))
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	absOut, err := filepath.Abs(*outPath)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(absOut), 0o700); err != nil {
		return err
	}
	escaped := strings.ReplaceAll(absOut, "'", "''")
	if _, err := st.DB().ExecContext(ctx, fmt.Sprintf("VACUUM INTO '%s'", escaped)); err != nil {
		return fmt.Errorf("backup vacuum into: %w", err)
	}
	if err := os.Chmod(absOut, 0o600); err != nil {
		return err
	}
	fmt.Printf("Online consistent backup written to %s (credential.key intentionally excluded)\n", absOut)
	return nil
}

func runMCPProxy(args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ExitOnError)
	endpoint := fs.String("url", "http://127.0.0.1:8080/mcp", "Running Cadence daemon MCP endpoint URL")
	token := fs.String("token", os.Getenv("CADENCE_MCP_TOKEN"), "Project MCP API token")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return mcp.RunStdioProxy(context.Background(), *endpoint, *token, os.Stdin, os.Stdout)
}

func seedSampleProject(ctx context.Context, svc *service.Service, ensureLocalUser bool) error {
	existing, err := svc.Store().ListProjects(ctx)
	if err != nil || len(existing) > 0 {
		return err
	}
	var seedUserID string
	if ensureLocalUser {
		u, err := svc.EnsureLocalUser(ctx)
		if err != nil {
			return err
		}
		seedUserID = u.ID
	}
	proj, err := svc.CreateProject(ctx, service.CreateProjectInput{
		Key:               "CORE",
		Name:              "Core Platform",
		Description:       "Primary SaaS API, auth boundaries, and customer dashboard.",
		DefaultBranch:     "main",
		AutonomyMode:      domain.AutonomyRiskGated,
		BudgetLimitUSD:    75,
		SeedStarterAgents: true,
	})
	if err != nil {
		return err
	}
	agents, _ := svc.Store().ListAgents(ctx, proj.ID)
	agentByHandle := map[string]string{}
	for _, a := range agents {
		agentByHandle[a.Handle] = a.ID
	}

	ep1, _ := svc.CreateEpic(ctx, proj.Key, seedUserID, service.CreateEpicInput{
		Title:       "Enterprise Auth & SSO",
		Description: "Argon2id authentication, session hardening, and SAML/OIDC SSO.",
		Color:       "#6554C0",
	})
	ep2, _ := svc.CreateEpic(ctx, proj.Key, seedUserID, service.CreateEpicInput{
		Title:       "Billing & Usage Metering",
		Description: "Real-time token and USD budget metering with automated circuit breakers.",
		Color:       "#00875A",
	})

	i1, _ := svc.CreateIssue(ctx, proj.Key, seedUserID, service.CreateIssueInput{
		EpicID:          ep1.ID,
		IssueType:       domain.IssueTypeStory,
		Title:           "Implement Argon2id password hashing and opaque sessions",
		Description:     "Store salted Argon2id hashes and SHA-256 hashed session tokens with HttpOnly/SameSite cookies.",
		Discipline:      domain.DisciplineSecurity,
		StoryPoints:     5,
		Priority:        domain.PriorityHighest,
		Status:          domain.StatusDone,
		Ready:           true,
		AssignedAgentID: agentByHandle["marcus-backend"],
		AcceptanceCriteria: []store.AcceptanceCriterion{
			{Text: "Passwords hashed with OWASP Argon2id parameters", Done: true},
			{Text: "Session tokens stored only as SHA-256 digests", Done: true},
			{Text: "Unit and race tests pass", Done: true},
		},
	})
	i2, _ := svc.CreateIssue(ctx, proj.Key, seedUserID, service.CreateIssueInput{
		EpicID:          ep1.ID,
		IssueType:       domain.IssueTypeStory,
		Title:           "Build SSO provider configuration UI in Project Settings",
		Description:     "Allow workspace admins to configure OIDC issuer, client ID, and allowed email domains.",
		Discipline:      domain.DisciplineFrontend,
		StoryPoints:     3,
		Priority:        domain.PriorityHigh,
		Status:          domain.StatusInReview,
		Ready:           true,
		AssignedAgentID: agentByHandle["elena-frontend"],
		AcceptanceCriteria: []store.AcceptanceCriterion{
			{Text: "Settings tab renders clean Light & Dark forms", Done: true},
			{Text: "Client secret is masked after save", Done: false},
		},
	})
	i3, _ := svc.CreateIssue(ctx, proj.Key, seedUserID, service.CreateIssueInput{
		EpicID:          ep1.ID,
		IssueType:       domain.IssueTypeTask,
		Title:           "Add per-IP login rate limiter and audit trail",
		Description:     "Throttle brute-force login bursts and record denied attempts in audit_events.",
		Discipline:      domain.DisciplineBackend,
		StoryPoints:     3,
		Priority:        domain.PriorityHigh,
		Status:          domain.StatusInProgress,
		Ready:           true,
		AssignedAgentID: agentByHandle["marcus-backend"],
		AcceptanceCriteria: []store.AcceptanceCriterion{
			{Text: "Returns 429 after 10 attempts/min per IP", Done: false},
			{Text: "Adversarial regression test proves lockout", Done: false},
		},
	})
	i4, _ := svc.CreateIssue(ctx, proj.Key, seedUserID, service.CreateIssueInput{
		EpicID:          ep2.ID,
		IssueType:       domain.IssueTypeStory,
		Title:           "Stream real token & USD cost from headless CLI runners",
		Description:     "Capture exact input/output tokens and total_cost_usd from Claude & Gemini stream-json events.",
		Discipline:      domain.DisciplineBackend,
		StoryPoints:     5,
		Priority:        domain.PriorityHigh,
		Status:          domain.StatusTodo,
		Ready:           true,
		AssignedAgentID: agentByHandle["marcus-backend"],
	})
	i5, _ := svc.CreateIssue(ctx, proj.Key, seedUserID, service.CreateIssueInput{
		EpicID:      ep2.ID,
		IssueType:   domain.IssueTypeBug,
		Title:       "Fix detached HEAD merge safeguard in integration worktree",
		Description: "Ensure CurrentBranch returns ErrDetachedHEAD instead of falling back to main.",
		Discipline:  domain.DisciplineDevOps,
		StoryPoints: 2,
		Priority:    domain.PriorityHighest,
		Status:      domain.StatusBacklog,
		Ready:       false,
	})

	_, _ = svc.AddIssueDependency(ctx, proj.Key, i2.Key, i1.Key, "blocks")
	_, _ = svc.AddIssueDependency(ctx, proj.Key, i3.Key, i1.Key, "blocks")
	_, _ = svc.AddIssueDependency(ctx, proj.Key, i4.Key, i3.Key, "blocks")
	_, _ = svc.AddIssueDependency(ctx, proj.Key, i5.Key, i4.Key, "blocks")

	// Mark i2 as needing human merge approval so the Inbox immediately shows real workflow value.
	needsHuman := true
	reason := "QA verified — awaiting human review of SSO domain allowlist"
	_, _ = svc.UpdateIssue(ctx, proj.Key, i2.Key, seedUserID, service.UpdateIssueInput{
		NeedsHuman:  &needsHuman,
		HumanReason: &reason,
	})
	_, _ = svc.AddComment(ctx, proj.Key, i3.Key, seedUserID, service.AddCommentInput{
		Body: "@marcus-backend make sure X-Forwarded-For is ignored unless explicitly trusted, and include an adversarial test.",
	})

	// Seed sample outcome telemetry & engineering lessons ONLY when --seed demo flag is explicitly used.
	_ = svc.Store().RecordStoryOutcome(ctx, store.StoryOutcome{
		ID: uuid.NewString(), ProjectID: proj.ID, IssueID: i1.ID,
		AgentProvider: "claude", AgentModel: "claude-sonnet-4-6", Discipline: "security",
		StoryPoints: 5, ShapeKey: "security", TerminalStatus: "done",
		FirstPassClean: true, ReviewRounds: 0, HealAttempts: 0, TokensTotal: 42800, CostUSD: 0.38,
	})
	_, _ = svc.Store().CreateMemory(ctx, store.Memory{
		ID: uuid.NewString(), ProjectID: proj.ID, Scope: "project", SourceIssueID: i1.ID,
		SourceKind: "qa_rejection", Category: "security", FilePattern: "internal/api/",
		ErrorEvidence: "frame-ancestors 'none' blocked /previews/ iframe",
		Lesson:        "Exempt /previews/* from DENY framing headers with X-Frame-Options: SAMEORIGIN and frame-ancestors 'self'.",
		Effective:     true,
	})
	_, _ = svc.Store().CreateMemory(ctx, store.Memory{
		ID: uuid.NewString(), ProjectID: proj.ID, Scope: "global",
		SourceKind: "merge_heal", Category: "git", FilePattern: "internal/vcs/",
		ErrorEvidence: "detached HEAD returned main",
		Lesson:        "Run merges inside detached .worktrees/_integration and advance target refs atomically via git update-ref.",
		Effective:     true,
	})
	return nil
}

type storeCredResolver struct {
	st     *store.Store
	encKey []byte
}

func (r *storeCredResolver) Resolve(ctx context.Context, projectID, host string) (broker.Credential, error) {
	p, err := r.st.GetProjectByKeyOrID(ctx, projectID)
	if err != nil {
		return broker.Credential{}, err
	}
	if !hostallow.Contains(p.AllowedHosts, host) {
		return broker.Credential{}, fmt.Errorf("host %q not in project allowed_hosts", host)
	}
	if p.GitCredentialEncrypted == "" {
		return broker.Credential{}, fmt.Errorf("no stored git credential")
	}
	pt, err := secret.Decrypt(p.GitCredentialEncrypted, r.encKey)
	if err != nil {
		return broker.Credential{}, err
	}
	user := p.GitUsername
	if user == "" {
		user = "x-access-token"
	}
	return broker.Credential{Username: user, Password: pt}, nil
}
