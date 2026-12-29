// Package service is Cadence's single shared domain service layer.
// HTTP handlers, MCP tools, CLI commands, and background reconcilers are thin
// adapters over Service so business logic, validation, history tracking, and
// SSE event publication never drift across transports.
package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/fabianrwx/cadence/internal/auth"
	"github.com/fabianrwx/cadence/internal/dag"
	"github.com/fabianrwx/cadence/internal/domain"
	"github.com/fabianrwx/cadence/internal/events"
	"github.com/fabianrwx/cadence/internal/hostallow"
	"github.com/fabianrwx/cadence/internal/notify"
	"github.com/fabianrwx/cadence/internal/secret"
	"github.com/fabianrwx/cadence/internal/store"
	"github.com/fabianrwx/cadence/internal/vcs"
	"github.com/fabianrwx/cadence/presets"
)

var (
	ErrValidation   = errors.New("validation error")
	ErrForbidden    = errors.New("forbidden")
	ErrUnauthorized = errors.New("unauthorized")
	ErrCrossProject = errors.New("cross-project reference rejected")
	ErrGitOperation = errors.New("git operation failed")
)

// Service orchestrates all core domain operations.
type Service struct {
	store            *store.Store
	bus              *events.Bus
	encKey           []byte
	reposDir         string
	toolsDir         string
	miseDir          string
	npmCommand       string
	miseCommand      string
	githubBaseURL    string
	managedReposOnly bool

	setupMu        sync.Mutex
	setupTokenHash string

	installMu  sync.Mutex
	installing map[string]bool
}

// New creates a shared Service instance.
func New(st *store.Store, bus *events.Bus, encKey []byte) *Service {
	if bus == nil {
		bus = events.NewBus()
	}
	return &Service{store: st, bus: bus, encKey: encKey}
}

func (s *Service) Store() *store.Store { return s.store }
func (s *Service) Bus() *events.Bus    { return s.bus }

// SetReposDir configures the base directory where Cadence stores managed clones
// (typically <data-dir>/repos).
func (s *Service) SetReposDir(dir string) {
	s.reposDir = strings.TrimSpace(dir)
}

func (s *Service) ReposDir() string { return s.reposDir }

// SetManagedReposOnly restricts repository clone destinations to subdirectories
// of ReposDir (enabled in multi-user team mode to prevent arbitrary disk writes).
func (s *Service) SetManagedReposOnly(v bool) {
	s.managedReposOnly = v
}

func (s *Service) ManagedReposOnly() bool { return s.managedReposOnly }

// --- Auth & Users ---

// EnsureLocalUser guarantees a default local admin user exists in local-first mode.
func (s *Service) EnsureLocalUser(ctx context.Context) (store.User, error) {
	u, err := s.store.GetUserByUsername(ctx, "local")
	if err == nil {
		return u, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return store.User{}, err
	}
	return s.store.CreateUser(ctx, store.User{
		ID:             uuid.NewString(),
		Username:       "local",
		DisplayName:    "Engineering Lead",
		Email:          "local@cadence.dev",
		AvatarInitials: "EL",
		Role:           "admin",
	})
}

func validateNewUserInput(username, displayName, password string) (normUser, normDisplay string, err error) {
	normUser = strings.ToLower(strings.TrimSpace(username))
	normDisplay = strings.TrimSpace(displayName)
	if len(normUser) < 2 || len(normUser) > 64 {
		return "", "", fmt.Errorf("%w: username must be 2-64 characters", ErrValidation)
	}
	for _, ch := range normUser {
		if !((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '.' || ch == '_' || ch == '-') {
			return "", "", fmt.Errorf("%w: username may only contain lowercase letters, numbers, '.', '_', and '-'", ErrValidation)
		}
	}
	if len(password) < 8 {
		return "", "", fmt.Errorf("%w: password must be at least 8 characters", ErrValidation)
	}
	if normDisplay == "" {
		normDisplay = normUser
	}
	return normUser, normDisplay, nil
}

func (s *Service) issueSession(ctx context.Context, userID string, ttl time.Duration) (string, error) {
	raw, hashed, err := auth.NewOpaqueToken()
	if err != nil {
		return "", err
	}
	if ttl <= 0 {
		ttl = 7 * 24 * time.Hour
	}
	if err := s.store.CreateSession(ctx, store.Session{
		TokenHash: hashed,
		UserID:    userID,
		ExpiresAt: time.Now().UTC().Add(ttl).Format(time.RFC3339Nano),
	}); err != nil {
		return "", err
	}
	return raw, nil
}

// EnsureSetupToken generates an in-memory one-time admin setup token when no
// password-authenticated users exist yet. Returns ("", false, nil) once any
// password-authenticated user is present.
func (s *Service) EnsureSetupToken(ctx context.Context) (rawToken string, needed bool, err error) {
	count, err := s.store.CountPasswordUsers(ctx)
	if err != nil {
		return "", false, err
	}
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	if count > 0 {
		s.setupTokenHash = ""
		return "", false, nil
	}
	raw, hashed, err := auth.NewOpaqueToken()
	if err != nil {
		return "", false, err
	}
	s.setupTokenHash = hashed
	return raw, true, nil
}

// SetupRequired reports whether the instance has zero password-authenticated
// users and an active one-time startup setup token awaiting initial admin creation.
func (s *Service) SetupRequired(ctx context.Context) (bool, error) {
	count, err := s.store.CountPasswordUsers(ctx)
	if err != nil {
		return false, err
	}
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	if count > 0 {
		s.setupTokenHash = ""
		return false, nil
	}
	return s.setupTokenHash != "", nil
}

// CompleteInitialSetup verifies the one-time startup token in constant time,
// atomically creates the first admin user, invalidates the setup token, and
// issues a signed-in session token.
func (s *Service) CompleteInitialSetup(ctx context.Context, setupToken, username, displayName, email, password string, ttl time.Duration) (store.User, string, error) {
	s.setupMu.Lock()
	expectedHash := s.setupTokenHash
	s.setupMu.Unlock()

	if expectedHash == "" {
		return store.User{}, "", fmt.Errorf("%w: initial setup is not active", ErrForbidden)
	}
	provided := strings.TrimSpace(setupToken)
	if provided == "" || !auth.ConstantTimeEqual(auth.HashToken(provided), expectedHash) {
		return store.User{}, "", fmt.Errorf("%w: invalid one-time setup token", ErrUnauthorized)
	}

	normUser, normDisplay, err := validateNewUserInput(username, displayName, password)
	if err != nil {
		return store.User{}, "", err
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return store.User{}, "", err
	}

	u, err := s.store.CreateInitialAdminUser(ctx, store.User{
		ID:             uuid.NewString(),
		Username:       normUser,
		DisplayName:    normDisplay,
		Email:          strings.TrimSpace(email),
		AvatarInitials: initialsOf(normDisplay),
		PasswordHash:   hash,
		Role:           "admin",
	})
	if err != nil {
		return store.User{}, "", err
	}

	// Permanently invalidate the in-memory setup token once the first admin exists.
	s.setupMu.Lock()
	s.setupTokenHash = ""
	s.setupMu.Unlock()

	rawSess, err := s.issueSession(ctx, u.ID, ttl)
	if err != nil {
		return store.User{}, "", err
	}
	if auditErr := s.store.RecordAuditEvent(ctx, store.AuditEvent{
		ID:        uuid.NewString(),
		ActorType: "user",
		ActorID:   u.Username,
		Action:    "auth_initial_setup",
		Result:    "allowed",
		Reason:    "created initial admin account via one-time startup token",
	}); auditErr != nil {
		return store.User{}, "", fmt.Errorf("record initial setup audit: %w", auditErr)
	}
	return u, rawSess, nil
}

// CreateInvite creates a single-use, expiring team invite token (admin-only).
// The raw token is returned once and only its SHA-256 hash is persisted.
func (s *Service) CreateInvite(ctx context.Context, actor store.User, email, role string, ttl time.Duration) (store.UserInvite, string, error) {
	if actor.Role != "admin" {
		return store.UserInvite{}, "", fmt.Errorf("%w: admin role required to invite teammates", ErrForbidden)
	}
	role = strings.ToLower(strings.TrimSpace(role))
	if role == "" {
		role = "member"
	}
	if role != "admin" && role != "member" {
		return store.UserInvite{}, "", fmt.Errorf("%w: role must be 'admin' or 'member'", ErrValidation)
	}
	if ttl <= 0 {
		ttl = 72 * time.Hour
	}
	if ttl > 30*24*time.Hour {
		ttl = 30 * 24 * time.Hour
	}

	raw, hashed, err := auth.NewOpaqueToken()
	if err != nil {
		return store.UserInvite{}, "", err
	}
	inv, err := s.store.CreateUserInvite(ctx, store.UserInvite{
		ID:              uuid.NewString(),
		TokenHash:       hashed,
		Email:           strings.TrimSpace(email),
		Role:            role,
		CreatedByUserID: actor.ID,
		ExpiresAt:       time.Now().UTC().Add(ttl).Format(time.RFC3339Nano),
	})
	if err != nil {
		return store.UserInvite{}, "", err
	}
	if auditErr := s.store.RecordAuditEvent(ctx, store.AuditEvent{
		ID:        uuid.NewString(),
		ActorType: "user",
		ActorID:   actor.Username,
		Action:    "auth_invite_create",
		Result:    "allowed",
		Reason:    fmt.Sprintf("invited role=%s email=%s", inv.Role, inv.Email),
	}); auditErr != nil {
		return store.UserInvite{}, "", fmt.Errorf("record invite audit: %w", auditErr)
	}
	return inv, raw, nil
}

// InspectInvite returns public metadata for an unused, unexpired invite token.
func (s *Service) InspectInvite(ctx context.Context, rawToken string) (store.UserInvite, error) {
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return store.UserInvite{}, store.ErrNotFound
	}
	return s.store.GetPendingInviteByTokenHash(ctx, auth.HashToken(rawToken))
}

// AcceptInvite atomically consumes a single-use invite token, creates the
// teammate's user account, and issues a signed-in session token.
func (s *Service) AcceptInvite(ctx context.Context, rawToken, username, displayName, email, password string, ttl time.Duration) (store.User, string, error) {
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return store.User{}, "", fmt.Errorf("%w: invite token is required", ErrUnauthorized)
	}
	tokenHash := auth.HashToken(rawToken)
	// Fast fail before expensive Argon2id hashing if invite is invalid/expired/used.
	if _, err := s.store.GetPendingInviteByTokenHash(ctx, tokenHash); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return store.User{}, "", fmt.Errorf("%w: invite link is invalid, expired, or already used", ErrUnauthorized)
		}
		return store.User{}, "", err
	}

	normUser, normDisplay, err := validateNewUserInput(username, displayName, password)
	if err != nil {
		return store.User{}, "", err
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return store.User{}, "", err
	}

	u, err := s.store.ConsumeInviteAndCreateUser(ctx, tokenHash, store.User{
		ID:             uuid.NewString(),
		Username:       normUser,
		DisplayName:    normDisplay,
		Email:          strings.TrimSpace(email),
		AvatarInitials: initialsOf(normDisplay),
		PasswordHash:   hash,
	})
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return store.User{}, "", fmt.Errorf("%w: invite link is invalid, expired, or already used", ErrUnauthorized)
		}
		return store.User{}, "", err
	}

	rawSess, err := s.issueSession(ctx, u.ID, ttl)
	if err != nil {
		return store.User{}, "", err
	}
	if auditErr := s.store.RecordAuditEvent(ctx, store.AuditEvent{
		ID:        uuid.NewString(),
		ActorType: "user",
		ActorID:   u.Username,
		Action:    "auth_invite_accept",
		Result:    "allowed",
		Reason:    "registered account via single-use invite (role=" + u.Role + ")",
	}); auditErr != nil {
		return store.User{}, "", fmt.Errorf("record invite accept audit: %w", auditErr)
	}
	return u, rawSess, nil
}

func (s *Service) ListUsers(ctx context.Context, actor store.User) ([]store.User, error) {
	if actor.Role != "admin" {
		return nil, fmt.Errorf("%w: admin role required", ErrForbidden)
	}
	return s.store.ListUsers(ctx)
}

func (s *Service) ListInvites(ctx context.Context, actor store.User) ([]store.UserInvite, error) {
	if actor.Role != "admin" {
		return nil, fmt.Errorf("%w: admin role required", ErrForbidden)
	}
	return s.store.ListUserInvites(ctx)
}

func (s *Service) RevokeInvite(ctx context.Context, actor store.User, inviteID string) error {
	if actor.Role != "admin" {
		return fmt.Errorf("%w: admin role required", ErrForbidden)
	}
	return s.store.DeleteUserInvite(ctx, inviteID)
}

func (s *Service) DeleteUser(ctx context.Context, actor store.User, targetUserID string) error {
	if actor.Role != "admin" {
		return fmt.Errorf("%w: admin role required", ErrForbidden)
	}
	if actor.ID == targetUserID {
		return fmt.Errorf("%w: you cannot delete your own account", ErrValidation)
	}
	target, err := s.store.GetUserByID(ctx, targetUserID)
	if err != nil {
		return err
	}
	if target.Role == "admin" {
		admins, err := s.store.CountAdmins(ctx)
		if err != nil {
			return err
		}
		if admins <= 1 {
			return fmt.Errorf("%w: cannot remove the last admin user", ErrValidation)
		}
	}
	return s.store.DeleteUser(ctx, targetUserID)
}

// ChangeOwnPassword verifies the user's current password, updates it to a new
// Argon2id hash, and revokes all other active sessions.
func (s *Service) ChangeOwnPassword(ctx context.Context, actor store.User, currentPassword, newPassword, currentRawSession string) error {
	if len(newPassword) < 8 {
		return fmt.Errorf("%w: new password must be at least 8 characters", ErrValidation)
	}
	u, err := s.store.GetUserByID(ctx, actor.ID)
	if err != nil {
		return err
	}
	if u.PasswordHash == "" {
		return fmt.Errorf("%w: local user does not use password authentication", ErrValidation)
	}
	ok, err := auth.VerifyPassword(u.PasswordHash, currentPassword)
	if err != nil || !ok {
		return fmt.Errorf("%w: current password is incorrect", ErrUnauthorized)
	}
	hash, err := auth.HashPassword(newPassword)
	if err != nil {
		return err
	}
	if err := s.store.UpdateUserPasswordHash(ctx, u.ID, hash); err != nil {
		return err
	}
	keepHash := ""
	if strings.TrimSpace(currentRawSession) != "" {
		keepHash = auth.HashToken(strings.TrimSpace(currentRawSession))
	}
	if err := s.store.DeleteUserSessionsExcept(ctx, u.ID, keepHash); err != nil {
		return err
	}
	if auditErr := s.store.RecordAuditEvent(ctx, store.AuditEvent{
		ID:        uuid.NewString(),
		ActorType: "user",
		ActorID:   u.Username,
		Action:    "auth_password_change",
		Result:    "allowed",
		Reason:    "user updated own password and revoked other sessions",
	}); auditErr != nil {
		return fmt.Errorf("record password change audit: %w", auditErr)
	}
	return nil
}

// AdminResetUserPassword sets a new password for targetUserID and revokes all
// of their active sessions (admin-only).
func (s *Service) AdminResetUserPassword(ctx context.Context, actor store.User, targetUserID, newPassword string) error {
	if actor.Role != "admin" {
		return fmt.Errorf("%w: admin role required", ErrForbidden)
	}
	if len(newPassword) < 8 {
		return fmt.Errorf("%w: new password must be at least 8 characters", ErrValidation)
	}
	target, err := s.store.GetUserByID(ctx, targetUserID)
	if err != nil {
		return err
	}
	hash, err := auth.HashPassword(newPassword)
	if err != nil {
		return err
	}
	if err := s.store.UpdateUserPasswordHash(ctx, target.ID, hash); err != nil {
		return err
	}
	if err := s.store.DeleteUserSessionsExcept(ctx, target.ID, ""); err != nil {
		return err
	}
	if auditErr := s.store.RecordAuditEvent(ctx, store.AuditEvent{
		ID:        uuid.NewString(),
		ActorType: "user",
		ActorID:   actor.Username,
		Action:    "auth_password_reset",
		Result:    "allowed",
		Reason:    "admin reset password and revoked sessions for @" + target.Username,
	}); auditErr != nil {
		return fmt.Errorf("record password reset audit: %w", auditErr)
	}
	return nil
}

// AdminUpdateUserRole updates a team member's role between admin and member
// while ensuring at least one admin always remains.
func (s *Service) AdminUpdateUserRole(ctx context.Context, actor store.User, targetUserID, role string) (store.User, error) {
	if actor.Role != "admin" {
		return store.User{}, fmt.Errorf("%w: admin role required", ErrForbidden)
	}
	role = strings.ToLower(strings.TrimSpace(role))
	if role != "admin" && role != "member" {
		return store.User{}, fmt.Errorf("%w: role must be 'admin' or 'member'", ErrValidation)
	}
	target, err := s.store.GetUserByID(ctx, targetUserID)
	if err != nil {
		return store.User{}, err
	}
	if target.Role == "admin" && role != "admin" {
		admins, err := s.store.CountAdmins(ctx)
		if err != nil {
			return store.User{}, err
		}
		if admins <= 1 {
			return store.User{}, fmt.Errorf("%w: cannot demote the last remaining admin", ErrValidation)
		}
	}
	if err := s.store.UpdateUserRole(ctx, target.ID, role); err != nil {
		return store.User{}, err
	}
	target.Role = role
	if auditErr := s.store.RecordAuditEvent(ctx, store.AuditEvent{
		ID:        uuid.NewString(),
		ActorType: "user",
		ActorID:   actor.Username,
		Action:    "auth_role_change",
		Result:    "allowed",
		Reason:    fmt.Sprintf("updated @%s role to %s", target.Username, role),
	}); auditErr != nil {
		return store.User{}, fmt.Errorf("record role change audit: %w", auditErr)
	}
	return target, nil
}

func (s *Service) RegisterUser(ctx context.Context, username, displayName, email, password, role string) (store.User, error) {
	normUser, normDisplay, err := validateNewUserInput(username, displayName, password)
	if err != nil {
		return store.User{}, err
	}
	if role == "" {
		role = "admin"
	}
	if role != "admin" && role != "member" {
		return store.User{}, fmt.Errorf("%w: role must be 'admin' or 'member'", ErrValidation)
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return store.User{}, err
	}
	u, err := s.store.CreateUser(ctx, store.User{
		ID:             uuid.NewString(),
		Username:       normUser,
		DisplayName:    normDisplay,
		Email:          strings.TrimSpace(email),
		AvatarInitials: initialsOf(normDisplay),
		PasswordHash:   hash,
		Role:           role,
	})
	if err != nil {
		return store.User{}, err
	}
	// If an admin was created via CLI while a startup token existed, close setup.
	s.setupMu.Lock()
	s.setupTokenHash = ""
	s.setupMu.Unlock()
	return u, nil
}

func (s *Service) Login(ctx context.Context, username, password string, ttl time.Duration) (store.User, string, error) {
	u, err := s.store.GetUserByUsername(ctx, strings.ToLower(strings.TrimSpace(username)))
	if err != nil {
		return store.User{}, "", ErrUnauthorized
	}
	if u.PasswordHash == "" {
		return store.User{}, "", ErrUnauthorized
	}
	ok, err := auth.VerifyPassword(u.PasswordHash, password)
	if err != nil || !ok {
		return store.User{}, "", ErrUnauthorized
	}
	raw, err := s.issueSession(ctx, u.ID, ttl)
	if err != nil {
		return store.User{}, "", err
	}
	return u, raw, nil
}

func (s *Service) ValidateSession(ctx context.Context, rawToken string) (store.User, error) {
	if strings.TrimSpace(rawToken) == "" {
		return store.User{}, ErrUnauthorized
	}
	u, err := s.store.GetValidSessionUser(ctx, auth.HashToken(rawToken))
	if err != nil {
		return store.User{}, ErrUnauthorized
	}
	return u, nil
}

func (s *Service) Logout(ctx context.Context, rawToken string) error {
	if rawToken == "" {
		return nil
	}
	return s.store.DeleteSession(ctx, auth.HashToken(rawToken))
}

// --- Projects ---

type CreateProjectInput struct {
	Key                   string              `json:"key"`
	Name                  string              `json:"name"`
	Description           string              `json:"description"`
	RootDir               string              `json:"root_dir"`
	DefaultBranch         string              `json:"default_branch"`
	RepoURL               string              `json:"repo_url"`
	CloneRepo             bool                `json:"clone_repo"`
	GitUsername           string              `json:"git_username"`
	GitToken              string              `json:"git_token"`
	AllowedHosts          []string            `json:"allowed_hosts"`
	Stack                 []string            `json:"stack"`
	AutonomyMode          domain.AutonomyMode `json:"autonomy_mode"`
	PreQAGateEnabled      *bool               `json:"pre_qa_gate_enabled"`
	BudgetLimitUSD        float64             `json:"budget_limit_usd"`
	DefaultIssueBudgetUSD float64             `json:"default_issue_budget_usd"`
	SeedStarterAgents     bool                `json:"seed_starter_agents"`
}

func (s *Service) resolveCloneTarget(projectKey, requestedRootDir string) (string, error) {
	req := strings.TrimSpace(requestedRootDir)
	if req == "" {
		if s.reposDir == "" {
			return "", fmt.Errorf("%w: managed repositories directory is not configured; provide root_dir", ErrValidation)
		}
		baseAbs, err := filepath.Abs(s.reposDir)
		if err != nil {
			return "", fmt.Errorf("%w: invalid managed repositories directory: %v", ErrValidation, err)
		}
		target := filepath.Join(baseAbs, strings.ToLower(projectKey))
		if !isPathWithinDir(target, baseAbs) {
			return "", fmt.Errorf("%w: invalid clone destination path", ErrValidation)
		}
		return target, nil
	}

	if strings.HasPrefix(req, "-") {
		return "", fmt.Errorf("%w: invalid target directory", ErrValidation)
	}
	absTarget, err := filepath.Abs(req)
	if err != nil {
		return "", fmt.Errorf("%w: invalid target directory: %v", ErrValidation, err)
	}
	if s.managedReposOnly {
		if s.reposDir == "" {
			return "", fmt.Errorf("%w: custom clone paths are disabled in team mode", ErrForbidden)
		}
		baseAbs, err := filepath.Abs(s.reposDir)
		if err != nil || !isPathWithinDir(absTarget, baseAbs) {
			return "", fmt.Errorf("%w: clone destination must be inside the server's managed repositories directory", ErrForbidden)
		}
	}
	return absTarget, nil
}

func isPathWithinDir(target, baseDir string) bool {
	rel, err := filepath.Rel(baseDir, target)
	if err != nil {
		return false
	}
	return rel != "" && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func (s *Service) CreateProject(ctx context.Context, in CreateProjectInput) (store.Project, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return store.Project{}, fmt.Errorf("%w: project name is required", ErrValidation)
	}
	key, err := domain.NormalizeProjectKey(in.Key)
	if err != nil {
		return store.Project{}, fmt.Errorf("%w: %v", ErrValidation, err)
	}
	if in.AutonomyMode != "" && !domain.ValidAutonomyMode(in.AutonomyMode) {
		return store.Project{}, fmt.Errorf("%w: invalid autonomy mode %q", ErrValidation, in.AutonomyMode)
	}

	hosts, rejected := hostallow.NormalizeList(in.AllowedHosts)
	if len(rejected) > 0 {
		return store.Project{}, fmt.Errorf("%w: rejected allowed_hosts: %s", ErrValidation, strings.Join(rejected, "; "))
	}

	repoURL := strings.TrimSpace(in.RepoURL)
	rootDir := strings.TrimSpace(in.RootDir)
	defaultBranch := strings.TrimSpace(in.DefaultBranch)
	gitUser := strings.TrimSpace(in.GitUsername)
	gitToken := strings.TrimSpace(in.GitToken)

	var cloneHost string
	if in.CloneRepo {
		cloneHost, err = vcs.ValidateCloneURL(repoURL)
		if err != nil {
			return store.Project{}, fmt.Errorf("%w: %v", ErrValidation, err)
		}
		if len(hosts) == 0 {
			hosts = []string{cloneHost}
		} else if !hostallow.Contains(hosts, cloneHost) {
			return store.Project{}, fmt.Errorf("%w: repository host %q is not in allowed_hosts", ErrValidation, cloneHost)
		}
	} else if len(hosts) == 0 && repoURL != "" {
		if h := hostallow.HostFromRepoURL(repoURL); h != "" {
			if norm, err := hostallow.Normalize(h); err == nil {
				hosts = []string{norm}
			}
		}
	}

	var encCred string
	if gitToken != "" {
		if len(s.encKey) != 32 {
			return store.Project{}, fmt.Errorf("%w: credential encryption key not configured", ErrValidation)
		}
		encCred, err = secret.Encrypt(gitToken, s.encKey)
		if err != nil {
			return store.Project{}, fmt.Errorf("encrypt git credential: %w", err)
		}
	}

	_, apiTokenHash, err := auth.NewOpaqueToken()
	if err != nil {
		return store.Project{}, err
	}

	var clonedTarget string
	if in.CloneRepo {
		// Fail fast on duplicate key before running network/disk git clone.
		if _, existingErr := s.store.GetProjectByKeyOrID(ctx, key); existingErr == nil {
			return store.Project{}, fmt.Errorf("%w: project key or slug already exists", store.ErrConflict)
		} else if !errors.Is(existingErr, store.ErrNotFound) {
			return store.Project{}, existingErr
		}

		targetDir, err := s.resolveCloneTarget(key, rootDir)
		if err != nil {
			return store.Project{}, err
		}

		var cred *vcs.Credential
		if gitToken != "" {
			u := gitUser
			if u == "" {
				u = "x-access-token"
			}
			cred = &vcs.Credential{Username: u, Password: gitToken}
		}

		cloneCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		if err := vcs.CloneRepo(cloneCtx, repoURL, targetDir, cred, hosts); err != nil {
			return store.Project{}, fmt.Errorf("%w: %v", ErrGitOperation, err)
		}
		clonedTarget = targetDir
		rootDir = targetDir

		if defaultBranch == "" {
			if detected, bErr := vcs.CurrentBranch(ctx, targetDir); bErr == nil && detected != "" {
				defaultBranch = detected
			}
		}
	}

	preQAGate := true
	if in.PreQAGateEnabled != nil {
		preQAGate = *in.PreQAGateEnabled
	}

	proj, err := s.store.CreateProject(ctx, store.Project{
		ID:                     uuid.NewString(),
		Key:                    key,
		Slug:                   strings.ToLower(key),
		Name:                   name,
		Description:            strings.TrimSpace(in.Description),
		RootDir:                rootDir,
		DefaultBranch:          defaultBranch,
		Stack:                  in.Stack,
		APITokenHash:           apiTokenHash,
		RepoURL:                repoURL,
		GitUsername:            gitUser,
		GitCredentialEncrypted: encCred,
		AllowedHosts:           hosts,
		AutonomyMode:           in.AutonomyMode,
		PreQAGateEnabled:       preQAGate,
		BudgetLimitUSD:         in.BudgetLimitUSD,
		DefaultIssueBudgetUSD:  in.DefaultIssueBudgetUSD,
	})
	if err != nil {
		if clonedTarget != "" {
			_ = os.RemoveAll(clonedTarget)
		}
		return store.Project{}, err
	}

	if in.CloneRepo {
		if auditErr := s.store.RecordAuditEvent(ctx, store.AuditEvent{
			ID:        uuid.NewString(),
			ProjectID: proj.ID,
			ActorType: "user",
			ActorID:   "project-create",
			Action:    "git_repo_clone",
			Host:      cloneHost,
			Result:    "allowed",
			Reason:    "cloned into " + proj.RootDir,
		}); auditErr != nil {
			return store.Project{}, fmt.Errorf("record clone audit event: %w", auditErr)
		}
	}

	if in.SeedStarterAgents {
		if defs, err := presets.DefaultAgents(); err == nil {
			for _, d := range defs {
				_, _ = s.store.CreateAgent(ctx, store.Agent{
					ID:           uuid.NewString(),
					ProjectID:    proj.ID,
					Name:         d.Name,
					Handle:       d.Handle,
					Provider:     d.Provider,
					Model:        d.Model,
					CLICommand:   d.CLICommand,
					Role:         domain.AgentRole(d.Role),
					Discipline:   domain.Discipline(d.Discipline),
					EffortTier:   d.EffortTier,
					AvatarColor:  d.AvatarColor,
					SystemPrompt: d.SystemPrompt,
					Status:       "idle",
					Enabled:      true,
				})
			}
		}
	}

	s.bus.Publish(events.Event{Type: "project.created", ProjectID: proj.ID, EntityID: proj.ID, Payload: proj})
	return proj, nil
}

// SyncProjectRepo fetches pruned refs from the project's allowlisted remote URL
// (outside any DB transaction) and fast-forwards the default branch if clean.
func (s *Service) SyncProjectRepo(ctx context.Context, keyOrID, actorID string) (vcs.SyncResult, error) {
	proj, err := s.store.GetProjectByKeyOrID(ctx, keyOrID)
	if err != nil {
		return vcs.SyncResult{}, err
	}
	if strings.TrimSpace(proj.RootDir) == "" {
		return vcs.SyncResult{}, fmt.Errorf("%w: project has no local repository directory configured", ErrValidation)
	}
	if strings.TrimSpace(proj.RepoURL) == "" {
		return vcs.SyncResult{}, fmt.Errorf("%w: project has no remote repository URL configured", ErrValidation)
	}

	host, err := vcs.ValidateCloneURL(proj.RepoURL)
	if err != nil {
		return vcs.SyncResult{}, fmt.Errorf("%w: %v", ErrValidation, err)
	}
	if !hostallow.Contains(proj.AllowedHosts, host) {
		return vcs.SyncResult{}, fmt.Errorf("%w: repository host %q is not in project's allowed_hosts", ErrValidation, host)
	}

	var cred *vcs.Credential
	if proj.GitCredentialEncrypted != "" {
		if len(s.encKey) != 32 {
			return vcs.SyncResult{}, fmt.Errorf("%w: credential encryption key not configured", ErrValidation)
		}
		tok, decErr := secret.Decrypt(proj.GitCredentialEncrypted, s.encKey)
		if decErr != nil {
			return vcs.SyncResult{}, fmt.Errorf("decrypt git credential: %w", decErr)
		}
		user := proj.GitUsername
		if user == "" {
			user = "x-access-token"
		}
		cred = &vcs.Credential{Username: user, Password: tok}
	}

	fetchCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	res, err := vcs.FetchOrigin(fetchCtx, proj.RootDir, proj.RepoURL, proj.DefaultBranch, cred, proj.AllowedHosts)
	if err != nil {
		if auditErr := s.store.RecordAuditEvent(ctx, store.AuditEvent{
			ID:        uuid.NewString(),
			ProjectID: proj.ID,
			ActorType: "user",
			ActorID:   actorID,
			Action:    "git_repo_sync",
			Host:      host,
			Result:    "error",
			Reason:    err.Error(),
		}); auditErr != nil {
			return vcs.SyncResult{}, fmt.Errorf("%w: %v (and audit log failed: %v)", ErrGitOperation, err, auditErr)
		}
		return vcs.SyncResult{}, fmt.Errorf("%w: %v", ErrGitOperation, err)
	}

	reason := "fetched origin"
	if res.FastForwarded {
		reason = "fast-forwarded " + res.Branch + " to " + res.HeadSHA
	}
	if auditErr := s.store.RecordAuditEvent(ctx, store.AuditEvent{
		ID:        uuid.NewString(),
		ProjectID: proj.ID,
		ActorType: "user",
		ActorID:   actorID,
		Action:    "git_repo_sync",
		Host:      host,
		Result:    "allowed",
		Reason:    reason,
	}); auditErr != nil {
		return vcs.SyncResult{}, fmt.Errorf("record sync audit event: %w", auditErr)
	}

	s.bus.Publish(events.Event{Type: "project.synced", ProjectID: proj.ID, EntityID: proj.ID, Payload: res})
	return res, nil
}

// TestProjectWebhook delivers a signed test_ping notification to the project's
// configured Slack, Discord, or custom webhook endpoint.
func (s *Service) TestProjectWebhook(ctx context.Context, keyOrID, actorID string) (notify.DeliveryResult, error) {
	proj, err := s.store.GetProjectByKeyOrID(ctx, keyOrID)
	if err != nil {
		return notify.DeliveryResult{}, err
	}
	if strings.TrimSpace(proj.WebhookURL) == "" {
		return notify.DeliveryResult{}, fmt.Errorf("%w: no webhook_url configured for project %s", ErrValidation, proj.Key)
	}
	var signingSecret string
	if proj.WebhookSecretEncrypted != "" && len(s.encKey) == 32 {
		pt, decErr := secret.Decrypt(proj.WebhookSecretEncrypted, s.encKey)
		if decErr != nil {
			return notify.DeliveryResult{}, fmt.Errorf("decrypt webhook secret: %w", decErr)
		}
		signingSecret = pt
	}
	res, err := notify.Deliver(ctx, proj.WebhookURL, signingSecret, notify.Message{
		Event:      notify.EventTestPing,
		ProjectKey: proj.Key,
		EntityID:   proj.ID,
		Title:      fmt.Sprintf("Cadence test notification for %s", proj.Key),
		Summary:    fmt.Sprintf("Outbound notifications are connected cleanly (%s format).", notify.DetectFormat(proj.WebhookURL)),
		Severity:   "info",
		Timestamp:  time.Now().UTC().Format(time.RFC3339),
	})
	auditRes := "allowed"
	auditReason := fmt.Sprintf("test_ping delivered (%s, HTTP %d)", res.Format, res.StatusCode)
	if err != nil {
		auditRes = "error"
		auditReason = err.Error()
	}
	if auditErr := s.store.RecordAuditEvent(ctx, store.AuditEvent{
		ID:        uuid.NewString(),
		ProjectID: proj.ID,
		ActorType: "user",
		ActorID:   actorID,
		Action:    "webhook_test",
		Host:      hostallow.HostFromRepoURL(proj.WebhookURL),
		Result:    auditRes,
		Reason:    auditReason,
	}); auditErr != nil {
		return res, fmt.Errorf("record webhook test audit: %w", auditErr)
	}
	if err != nil {
		return res, fmt.Errorf("%w: %v", ErrGitOperation, err)
	}
	return res, nil
}

// RefineIssueSpecFields safely updates only specification fields (description,
// acceptance criteria, story points, discipline) without permitting status or
// workflow bypasses. Called by MCP tool cadence_refine_issue.
func (s *Service) RefineIssueSpecFields(ctx context.Context, projKeyOrID, issueKey, description string, acItems []string, storyPoints int, discipline domain.Discipline) (store.Issue, error) {
	proj, err := s.store.GetProjectByKeyOrID(ctx, projKeyOrID)
	if err != nil {
		return store.Issue{}, err
	}
	iss, err := s.store.GetIssue(ctx, proj.ID, issueKey)
	if err != nil {
		return store.Issue{}, err
	}
	expected := iss.Status
	if strings.TrimSpace(description) != "" {
		iss.Description = strings.TrimSpace(description)
	}
	if len(acItems) > 0 {
		nextAC := make([]store.AcceptanceCriterion, 0, len(acItems))
		for _, text := range acItems {
			text = strings.TrimSpace(text)
			if text == "" {
				continue
			}
			nextAC = append(nextAC, store.AcceptanceCriterion{
				ID:   uuid.NewString()[:8],
				Text: text,
				Done: false,
			})
		}
		if len(nextAC) > 0 {
			iss.AcceptanceCriteria = nextAC
		}
	}
	if storyPoints > 0 {
		iss.StoryPoints = storyPoints
	}
	if discipline != "" && domain.ValidDiscipline(discipline) {
		iss.Discipline = discipline
	}
	updated, err := s.store.UpdateIssue(ctx, iss, expected)
	if err != nil {
		return store.Issue{}, err
	}
	s.bus.Publish(events.Event{Type: "issue.updated", ProjectID: proj.ID, EntityID: updated.ID, Payload: updated})
	return updated, nil
}

type UpdateProjectInput struct {
	Name                  *string              `json:"name"`
	Description           *string              `json:"description"`
	RootDir               *string              `json:"root_dir"`
	DefaultBranch         *string              `json:"default_branch"`
	RepoURL               *string              `json:"repo_url"`
	GitUsername           *string              `json:"git_username"`
	GitToken              *string              `json:"git_token"`
	AllowedHosts          *[]string            `json:"allowed_hosts"`
	AutonomyMode          *domain.AutonomyMode `json:"autonomy_mode"`
	MaxConcurrentRuns     *int                 `json:"max_concurrent_runs"`
	MaxReworkRounds       *int                 `json:"max_rework_rounds"`
	MaxHealAttempts       *int                 `json:"max_heal_attempts"`
	ProtectedGlobs        *[]string            `json:"protected_globs"`
	TestCommand           *string              `json:"test_command"`
	PreviewCommand        *string              `json:"preview_command"`
	PreQAGateEnabled      *bool                `json:"pre_qa_gate_enabled"`
	GitHubSyncEnabled     *bool                `json:"github_sync_enabled"`
	GitHubSyncLabel       *string              `json:"github_sync_label"`
	WebhookURL            *string              `json:"webhook_url"`
	WebhookSecret         *string              `json:"webhook_secret"`
	WebhookEvents         *[]string            `json:"webhook_events"`
	BudgetLimitUSD         *float64             `json:"budget_limit_usd"`
	DefaultIssueBudgetUSD  *float64             `json:"default_issue_budget_usd"`
	ApplyIssueBudgetToOpen *bool                `json:"apply_issue_budget_to_open"`
}

func (s *Service) UpdateProject(ctx context.Context, keyOrID string, in UpdateProjectInput) (store.Project, error) {
	p, err := s.store.GetProjectByKeyOrID(ctx, keyOrID)
	if err != nil {
		return store.Project{}, err
	}
	if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
		p.Name = strings.TrimSpace(*in.Name)
	}
	if in.Description != nil {
		p.Description = strings.TrimSpace(*in.Description)
	}
	if in.RootDir != nil {
		p.RootDir = strings.TrimSpace(*in.RootDir)
	}
	if in.DefaultBranch != nil && strings.TrimSpace(*in.DefaultBranch) != "" {
		p.DefaultBranch = strings.TrimSpace(*in.DefaultBranch)
	}
	if in.RepoURL != nil {
		p.RepoURL = strings.TrimSpace(*in.RepoURL)
	}
	if in.GitUsername != nil {
		p.GitUsername = strings.TrimSpace(*in.GitUsername)
	}
	if in.AllowedHosts != nil {
		hosts, rejected := hostallow.NormalizeList(*in.AllowedHosts)
		if len(rejected) > 0 {
			return store.Project{}, fmt.Errorf("%w: rejected allowed_hosts: %s", ErrValidation, strings.Join(rejected, "; "))
		}
		p.AllowedHosts = hosts
	}
	if in.GitToken != nil && strings.TrimSpace(*in.GitToken) != "" {
		if len(s.encKey) != 32 {
			return store.Project{}, fmt.Errorf("%w: credential encryption key not configured", ErrValidation)
		}
		enc, err := secret.Encrypt(strings.TrimSpace(*in.GitToken), s.encKey)
		if err != nil {
			return store.Project{}, err
		}
		p.GitCredentialEncrypted = enc
	}
	if in.AutonomyMode != nil {
		if !domain.ValidAutonomyMode(*in.AutonomyMode) {
			return store.Project{}, fmt.Errorf("%w: invalid autonomy mode", ErrValidation)
		}
		p.AutonomyMode = *in.AutonomyMode
	}
	if in.MaxConcurrentRuns != nil && *in.MaxConcurrentRuns > 0 {
		p.MaxConcurrentRuns = *in.MaxConcurrentRuns
	}
	if in.MaxReworkRounds != nil && *in.MaxReworkRounds > 0 {
		p.MaxReworkRounds = *in.MaxReworkRounds
	}
	if in.MaxHealAttempts != nil && *in.MaxHealAttempts > 0 {
		p.MaxHealAttempts = *in.MaxHealAttempts
	}
	if in.ProtectedGlobs != nil {
		p.ProtectedGlobs = *in.ProtectedGlobs
	}
	if in.TestCommand != nil {
		p.TestCommand = strings.TrimSpace(*in.TestCommand)
	}
	if in.PreviewCommand != nil {
		p.PreviewCommand = strings.TrimSpace(*in.PreviewCommand)
	}
	if in.PreQAGateEnabled != nil {
		p.PreQAGateEnabled = *in.PreQAGateEnabled
	}
	if in.GitHubSyncEnabled != nil {
		p.GitHubSyncEnabled = *in.GitHubSyncEnabled
	}
	if in.GitHubSyncLabel != nil {
		p.GitHubSyncLabel = strings.TrimSpace(*in.GitHubSyncLabel)
	}
	if in.WebhookURL != nil {
		raw := strings.TrimSpace(*in.WebhookURL)
		if raw != "" {
			if _, err := notify.ValidateWebhookURL(raw); err != nil {
				return store.Project{}, fmt.Errorf("%w: %v", ErrValidation, err)
			}
		}
		p.WebhookURL = raw
	}
	if in.WebhookSecret != nil {
		trimmed := strings.TrimSpace(*in.WebhookSecret)
		if trimmed == "" {
			p.WebhookSecretEncrypted = ""
		} else {
			if len(s.encKey) != 32 {
				return store.Project{}, fmt.Errorf("%w: credential encryption key not configured", ErrValidation)
			}
			enc, err := secret.Encrypt(trimmed, s.encKey)
			if err != nil {
				return store.Project{}, fmt.Errorf("encrypt webhook secret: %w", err)
			}
			p.WebhookSecretEncrypted = enc
		}
	}
	if in.WebhookEvents != nil {
		normEvs, err := notify.NormalizeEvents(*in.WebhookEvents)
		if err != nil {
			return store.Project{}, fmt.Errorf("%w: %v", ErrValidation, err)
		}
		p.WebhookEvents = normEvs
	}
	if in.BudgetLimitUSD != nil {
		if math.IsNaN(*in.BudgetLimitUSD) || math.IsInf(*in.BudgetLimitUSD, 0) || *in.BudgetLimitUSD <= 0 {
			return store.Project{}, fmt.Errorf("%w: budget_limit_usd must be greater than 0", ErrValidation)
		}
		p.BudgetLimitUSD = *in.BudgetLimitUSD
	}
	if in.DefaultIssueBudgetUSD != nil {
		if math.IsNaN(*in.DefaultIssueBudgetUSD) || math.IsInf(*in.DefaultIssueBudgetUSD, 0) || *in.DefaultIssueBudgetUSD <= 0 {
			return store.Project{}, fmt.Errorf("%w: default_issue_budget_usd must be greater than 0", ErrValidation)
		}
		p.DefaultIssueBudgetUSD = *in.DefaultIssueBudgetUSD
	}

	updated, err := s.store.UpdateProject(ctx, p)
	if err != nil {
		return store.Project{}, err
	}
	if in.ApplyIssueBudgetToOpen != nil && *in.ApplyIssueBudgetToOpen && updated.DefaultIssueBudgetUSD > 0 {
		changed, err := s.store.UpdateOpenIssueBudgets(ctx, updated.ID, updated.DefaultIssueBudgetUSD)
		if err != nil {
			return store.Project{}, err
		}
		for _, ch := range changed {
			if ch.OldBudgetUSD != ch.Issue.BudgetUSD {
				if err := s.store.RecordHistory(ctx, store.IssueHistory{
					ID:        uuid.NewString(),
					ProjectID: updated.ID,
					IssueID:   ch.Issue.ID,
					Field:     "budget_usd",
					OldValue:  fmt.Sprintf("$%.2f", ch.OldBudgetUSD),
					NewValue:  fmt.Sprintf("$%.2f", ch.Issue.BudgetUSD),
				}); err != nil {
					return store.Project{}, err
				}
			}
			s.bus.Publish(events.Event{Type: "issue.updated", ProjectID: updated.ID, EntityID: ch.Issue.ID, Payload: ch.Issue})
		}
	}
	s.bus.Publish(events.Event{Type: "project.updated", ProjectID: updated.ID, EntityID: updated.ID, Payload: updated})
	return updated, nil
}

// --- Epics & DAG ---

type CreateEpicInput struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Color       string `json:"color"`
}

func (s *Service) CreateEpic(ctx context.Context, projKeyOrID, actorUserID string, in CreateEpicInput) (store.Epic, error) {
	proj, err := s.store.GetProjectByKeyOrID(ctx, projKeyOrID)
	if err != nil {
		return store.Epic{}, err
	}
	if strings.TrimSpace(in.Title) == "" {
		return store.Epic{}, fmt.Errorf("%w: epic title is required", ErrValidation)
	}
	ep, err := s.store.CreateEpic(ctx, proj.Key, store.Epic{
		ID:              uuid.NewString(),
		ProjectID:       proj.ID,
		Title:           strings.TrimSpace(in.Title),
		Description:     strings.TrimSpace(in.Description),
		Color:           strings.TrimSpace(in.Color),
		CreatedByUserID: actorUserID,
	})
	if err != nil {
		return store.Epic{}, err
	}
	s.bus.Publish(events.Event{Type: "epic.created", ProjectID: proj.ID, EntityID: ep.ID, Payload: ep})
	return ep, nil
}

type DAGNode struct {
	Issue           store.Issue `json:"issue"`
	Column          int         `json:"column"`
	Row             int         `json:"row"`
	DownstreamCount int         `json:"downstream_count"`
}

type ProjectDAG struct {
	Nodes []DAGNode               `json:"nodes"`
	Edges []store.IssueDependency `json:"edges"`
}

// BuildProjectDAG computes topological layout and bottleneck counts for a project (or single epic).
func (s *Service) BuildProjectDAG(ctx context.Context, projectID, epicID string) (ProjectDAG, error) {
	issues, err := s.store.ListIssues(ctx, projectID)
	if err != nil {
		return ProjectDAG{}, err
	}
	deps, err := s.store.ListProjectDependencies(ctx, projectID)
	if err != nil {
		return ProjectDAG{}, err
	}

	filtered := make([]store.Issue, 0, len(issues))
	nodeIDs := make([]uuid.UUID, 0, len(issues))
	included := make(map[string]bool)
	for _, iss := range issues {
		if epicID != "" && iss.EpicID != epicID {
			continue
		}
		if uid, err := uuid.Parse(iss.ID); err == nil {
			filtered = append(filtered, iss)
			nodeIDs = append(nodeIDs, uid)
			included[iss.ID] = true
		}
	}

	edges := make([]dag.Edge, 0, len(deps))
	filteredDeps := make([]store.IssueDependency, 0, len(deps))
	for _, d := range deps {
		if d.LinkType != "blocks" || !included[d.IssueID] || !included[d.DependsOnIssueID] {
			continue
		}
		uDep, err1 := uuid.Parse(d.IssueID)
		uPre, err2 := uuid.Parse(d.DependsOnIssueID)
		if err1 == nil && err2 == nil {
			edges = append(edges, dag.Edge{PrereqID: uPre, DependentID: uDep})
			filteredDeps = append(filteredDeps, d)
		}
	}

	positions := dag.Layout(nodeIDs, edges)
	downstream := dag.DownstreamCounts(nodeIDs, edges)

	nodes := make([]DAGNode, 0, len(filtered))
	for _, iss := range filtered {
		uid, _ := uuid.Parse(iss.ID)
		p := positions[uid]
		nodes = append(nodes, DAGNode{
			Issue:           iss,
			Column:          p.Column,
			Row:             p.Row,
			DownstreamCount: downstream[uid],
		})
	}
	return ProjectDAG{Nodes: nodes, Edges: filteredDeps}, nil
}

// --- Issues ---

type CreateIssueInput struct {
	EpicID             string                      `json:"epic_id"`
	ParentIssueID      string                      `json:"parent_issue_id"`
	IssueType          domain.IssueType            `json:"issue_type"`
	Title              string                      `json:"title"`
	Description        string                      `json:"description"`
	AcceptanceCriteria []store.AcceptanceCriterion `json:"acceptance_criteria"`
	Discipline         domain.Discipline           `json:"discipline"`
	StoryPoints        int                         `json:"story_points"`
	Priority           domain.Priority             `json:"priority"`
	Labels             []string                    `json:"labels"`
	Status             domain.IssueStatus          `json:"status"`
	Ready              bool                        `json:"ready"`
	AssignedAgentID    string                      `json:"assigned_agent_id"`
	BudgetUSD          float64                     `json:"budget_usd"`
}

func (s *Service) CreateIssue(ctx context.Context, projKeyOrID, actorUserID string, in CreateIssueInput) (store.Issue, error) {
	proj, err := s.store.GetProjectByKeyOrID(ctx, projKeyOrID)
	if err != nil {
		return store.Issue{}, err
	}
	if strings.TrimSpace(in.Title) == "" {
		return store.Issue{}, fmt.Errorf("%w: issue title is required", ErrValidation)
	}
	if in.IssueType != "" && !domain.ValidIssueType(in.IssueType) {
		return store.Issue{}, fmt.Errorf("%w: invalid issue_type %q", ErrValidation, in.IssueType)
	}
	if in.Priority != "" && !domain.ValidPriority(in.Priority) {
		return store.Issue{}, fmt.Errorf("%w: invalid priority %q", ErrValidation, in.Priority)
	}
	if in.Status != "" && !domain.ValidIssueStatus(in.Status) {
		return store.Issue{}, fmt.Errorf("%w: invalid status %q", ErrValidation, in.Status)
	}
	if in.Discipline != "" && !domain.ValidDiscipline(in.Discipline) {
		return store.Issue{}, fmt.Errorf("%w: invalid discipline %q", ErrValidation, in.Discipline)
	}

	for i := range in.AcceptanceCriteria {
		if in.AcceptanceCriteria[i].ID == "" {
			in.AcceptanceCriteria[i].ID = uuid.NewString()
		}
	}

	assignedBy := ""
	if in.AssignedAgentID != "" {
		assignedBy = "user"
	}

	iss, err := s.store.CreateIssue(ctx, store.Issue{
		ID:                 uuid.NewString(),
		ProjectID:          proj.ID,
		EpicID:             in.EpicID,
		ParentIssueID:      in.ParentIssueID,
		IssueType:          in.IssueType,
		Title:              strings.TrimSpace(in.Title),
		Description:        in.Description,
		AcceptanceCriteria: in.AcceptanceCriteria,
		Discipline:         in.Discipline,
		StoryPoints:        in.StoryPoints,
		Priority:           in.Priority,
		Labels:             in.Labels,
		Status:             in.Status,
		Ready:              in.Ready,
		AssignedAgentID:    in.AssignedAgentID,
		AssignedBy:         assignedBy,
		ReporterUserID:     actorUserID,
		BudgetUSD:          in.BudgetUSD,
		CreatedByUserID:    actorUserID,
	})
	if err != nil {
		return store.Issue{}, err
	}

	if err := s.store.RecordHistory(ctx, store.IssueHistory{
		ID:          uuid.NewString(),
		ProjectID:   proj.ID,
		IssueID:     iss.ID,
		ActorUserID: actorUserID,
		Field:       "created",
		NewValue:    string(iss.Status),
	}); err != nil {
		return store.Issue{}, err
	}

	s.bus.Publish(events.Event{Type: "issue.created", ProjectID: proj.ID, EntityID: iss.ID, Payload: iss})
	return iss, nil
}

type UpdateIssueInput struct {
	EpicID             *string                      `json:"epic_id"`
	IssueType          *domain.IssueType            `json:"issue_type"`
	Title              *string                      `json:"title"`
	Description        *string                      `json:"description"`
	AcceptanceCriteria *[]store.AcceptanceCriterion `json:"acceptance_criteria"`
	Rank               *float64                     `json:"rank"`
	Discipline         *domain.Discipline           `json:"discipline"`
	StoryPoints        *int                         `json:"story_points"`
	Priority           *domain.Priority             `json:"priority"`
	Labels             *[]string                    `json:"labels"`
	Status             *domain.IssueStatus          `json:"status"`
	ExpectedStatus     *domain.IssueStatus          `json:"expected_status"`
	MergeState         *domain.MergeState           `json:"merge_state"`
	Ready              *bool                        `json:"ready"`
	AssignedAgentID    *string                      `json:"assigned_agent_id"`
	NeedsHuman         *bool                        `json:"needs_human"`
	HumanReason        *string                      `json:"human_reason"`
	BudgetUSD          *float64                     `json:"budget_usd"`
}

// UpdateIssue applies editable updates, optional CAS status transitions,
// Jira field-level history recording, and live SSE broadcast.
func (s *Service) UpdateIssue(ctx context.Context, projKeyOrID, issueIDOrKey, actorUserID string, in UpdateIssueInput) (store.Issue, error) {
	proj, err := s.store.GetProjectByKeyOrID(ctx, projKeyOrID)
	if err != nil {
		return store.Issue{}, err
	}
	cur, err := s.store.GetIssue(ctx, proj.ID, issueIDOrKey)
	if err != nil {
		return store.Issue{}, err
	}
	next := cur
	type change struct{ field, oldVal, newVal string }
	var changes []change

	if in.Title != nil && strings.TrimSpace(*in.Title) != "" && strings.TrimSpace(*in.Title) != cur.Title {
		next.Title = strings.TrimSpace(*in.Title)
		changes = append(changes, change{"title", cur.Title, next.Title})
	}
	if in.Description != nil && *in.Description != cur.Description {
		next.Description = *in.Description
		changes = append(changes, change{"description", "updated", "updated"})
	}
	if in.EpicID != nil && *in.EpicID != cur.EpicID {
		next.EpicID = *in.EpicID
		changes = append(changes, change{"epic", cur.EpicID, next.EpicID})
	}
	if in.IssueType != nil {
		if !domain.ValidIssueType(*in.IssueType) {
			return store.Issue{}, fmt.Errorf("%w: invalid issue_type", ErrValidation)
		}
		if *in.IssueType != cur.IssueType {
			next.IssueType = *in.IssueType
			changes = append(changes, change{"issue_type", string(cur.IssueType), string(next.IssueType)})
		}
	}
	if in.Priority != nil {
		if !domain.ValidPriority(*in.Priority) {
			return store.Issue{}, fmt.Errorf("%w: invalid priority", ErrValidation)
		}
		if *in.Priority != cur.Priority {
			next.Priority = *in.Priority
			changes = append(changes, change{"priority", string(cur.Priority), string(next.Priority)})
		}
	}
	if in.Discipline != nil {
		if !domain.ValidDiscipline(*in.Discipline) {
			return store.Issue{}, fmt.Errorf("%w: invalid discipline", ErrValidation)
		}
		if *in.Discipline != cur.Discipline {
			next.Discipline = *in.Discipline
			changes = append(changes, change{"discipline", string(cur.Discipline), string(next.Discipline)})
		}
	}
	if in.StoryPoints != nil && *in.StoryPoints != cur.StoryPoints {
		next.StoryPoints = *in.StoryPoints
		changes = append(changes, change{"story_points", fmt.Sprintf("%d", cur.StoryPoints), fmt.Sprintf("%d", next.StoryPoints)})
	}
	if in.Labels != nil {
		next.Labels = *in.Labels
	}
	if in.AcceptanceCriteria != nil {
		ac := *in.AcceptanceCriteria
		for i := range ac {
			if ac[i].ID == "" {
				ac[i].ID = uuid.NewString()
			}
		}
		next.AcceptanceCriteria = ac
	}
	if in.Rank != nil {
		next.Rank = *in.Rank
	}
	if in.Ready != nil && *in.Ready != cur.Ready {
		next.Ready = *in.Ready
		changes = append(changes, change{"ready", fmt.Sprintf("%v", cur.Ready), fmt.Sprintf("%v", next.Ready)})
	}
	if in.AssignedAgentID != nil && *in.AssignedAgentID != cur.AssignedAgentID {
		next.AssignedAgentID = *in.AssignedAgentID
		if next.AssignedAgentID != "" {
			next.AssignedBy = "user"
		} else {
			next.AssignedBy = ""
		}
		changes = append(changes, change{"assignee", cur.AssignedAgentID, next.AssignedAgentID})
	}
	if in.Status != nil {
		if !domain.ValidIssueStatus(*in.Status) {
			return store.Issue{}, fmt.Errorf("%w: invalid status", ErrValidation)
		}
		if *in.Status != cur.Status {
			next.Status = *in.Status
			// Moving to approved queues merge automatically under non-manual autonomy.
			if next.Status == domain.StatusApproved && next.MergeState == domain.MergeNone {
				if proj.AutonomyMode == domain.AutonomyManual {
					next.NeedsHuman = true
					next.HumanReason = "QA approved — awaiting human merge approval"
				} else {
					next.MergeState = domain.MergeQueued
				}
			}
			changes = append(changes, change{"status", string(cur.Status), string(next.Status)})
		}
	}
	if in.MergeState != nil && *in.MergeState != cur.MergeState {
		next.MergeState = *in.MergeState
		changes = append(changes, change{"merge_state", string(cur.MergeState), string(next.MergeState)})
	}
	if in.NeedsHuman != nil {
		next.NeedsHuman = *in.NeedsHuman
	}
	if in.HumanReason != nil {
		next.HumanReason = *in.HumanReason
	}
	if in.BudgetUSD != nil {
		if math.IsNaN(*in.BudgetUSD) || math.IsInf(*in.BudgetUSD, 0) || *in.BudgetUSD <= 0 {
			return store.Issue{}, fmt.Errorf("%w: budget_usd must be greater than 0", ErrValidation)
		}
		if *in.BudgetUSD != cur.BudgetUSD {
			next.BudgetUSD = *in.BudgetUSD
			changes = append(changes, change{"budget_usd", fmt.Sprintf("$%.2f", cur.BudgetUSD), fmt.Sprintf("$%.2f", next.BudgetUSD)})
		}
		// If the issue was paused due to a budget cap and the new budget exceeds
		// current spend, automatically clear the stale budget NeedsHuman flag.
		if in.NeedsHuman == nil && cur.NeedsHuman && store.IsBudgetHumanReason(cur.HumanReason) && next.BudgetUSD > next.CostUSD {
			next.NeedsHuman = false
			next.HumanReason = ""
		}
	}

	var expected domain.IssueStatus
	if in.ExpectedStatus != nil {
		expected = *in.ExpectedStatus
	}

	updated, err := s.store.UpdateIssue(ctx, next, expected)
	if err != nil {
		return store.Issue{}, err
	}

	for _, ch := range changes {
		if err := s.store.RecordHistory(ctx, store.IssueHistory{
			ID:          uuid.NewString(),
			ProjectID:   proj.ID,
			IssueID:     updated.ID,
			ActorUserID: actorUserID,
			Field:       ch.field,
			OldValue:    ch.oldVal,
			NewValue:    ch.newVal,
		}); err != nil {
			return store.Issue{}, err
		}
	}

	s.bus.Publish(events.Event{Type: "issue.updated", ProjectID: proj.ID, EntityID: updated.ID, Payload: updated})
	return updated, nil
}

// AddIssueDependency enforces same-project isolation and acyclic DAG invariants.
func (s *Service) AddIssueDependency(ctx context.Context, projKeyOrID, issueIDOrKey, dependsOnIDOrKey, linkType string) (store.IssueDependency, error) {
	proj, err := s.store.GetProjectByKeyOrID(ctx, projKeyOrID)
	if err != nil {
		return store.IssueDependency{}, err
	}
	// Resolve BOTH issues strictly within proj.ID (fixes Shepherd v1's cross-project bypass!).
	issue, err := s.store.GetIssue(ctx, proj.ID, issueIDOrKey)
	if err != nil {
		return store.IssueDependency{}, fmt.Errorf("%w: issue not in project", ErrCrossProject)
	}
	prereq, err := s.store.GetIssue(ctx, proj.ID, dependsOnIDOrKey)
	if err != nil {
		return store.IssueDependency{}, fmt.Errorf("%w: prerequisite issue not in project", ErrCrossProject)
	}
	if linkType == "" {
		linkType = "blocks"
	}
	if linkType == "blocks" {
		existingDeps, err := s.store.ListProjectDependencies(ctx, proj.ID)
		if err != nil {
			return store.IssueDependency{}, err
		}
		edges := make([]dag.Edge, 0, len(existingDeps))
		for _, d := range existingDeps {
			if d.LinkType != "blocks" {
				continue
			}
			uDep, err1 := uuid.Parse(d.IssueID)
			uPre, err2 := uuid.Parse(d.DependsOnIssueID)
			if err1 == nil && err2 == nil {
				edges = append(edges, dag.Edge{PrereqID: uPre, DependentID: uDep})
			}
		}
		uIssue, _ := uuid.Parse(issue.ID)
		uPrereq, _ := uuid.Parse(prereq.ID)
		if err := dag.ValidateNoCycle(uIssue, uPrereq, edges); err != nil {
			return store.IssueDependency{}, fmt.Errorf("%w: %v", ErrValidation, err)
		}
	}
	dep := store.IssueDependency{
		IssueID:          issue.ID,
		DependsOnIssueID: prereq.ID,
		ProjectID:        proj.ID,
		LinkType:         linkType,
	}
	if err := s.store.AddDependency(ctx, dep); err != nil {
		return store.IssueDependency{}, err
	}
	s.bus.Publish(events.Event{Type: "dependency.added", ProjectID: proj.ID, EntityID: issue.ID, Payload: dep})
	return dep, nil
}

// --- Comments & @Agent Directing ---

type AddCommentInput struct {
	Body       string `json:"body"`
	FilePath   string `json:"file_path"`
	LineNumber int    `json:"line_number"`
}

type AddCommentResult struct {
	Comment        store.IssueComment `json:"comment"`
	DirectedAgents []store.Agent      `json:"directed_agents"`
	QueuedRuns     []store.AgentRun   `json:"queued_runs"`
}

// AddComment posts a comment on an issue. Any @handle matching an enabled
// project agent elevates the comment to a human-to-agent directive and enqueues
// a directive run on that issue (wired directly into Milestone 2's Runner).
func (s *Service) AddComment(ctx context.Context, projKeyOrID, issueIDOrKey, actorUserID string, in AddCommentInput) (AddCommentResult, error) {
	proj, err := s.store.GetProjectByKeyOrID(ctx, projKeyOrID)
	if err != nil {
		return AddCommentResult{}, err
	}
	iss, err := s.store.GetIssue(ctx, proj.ID, issueIDOrKey)
	if err != nil {
		return AddCommentResult{}, err
	}
	body := strings.TrimSpace(in.Body)
	if body == "" {
		return AddCommentResult{}, fmt.Errorf("%w: comment body is required", ErrValidation)
	}

	mentions := domain.ExtractMentions(body)
	var directed []store.Agent
	for _, m := range mentions {
		if ag, err := s.store.GetAgentByHandle(ctx, proj.ID, m); err == nil && ag.Enabled {
			directed = append(directed, ag)
		}
	}

	kind := domain.CommentRegular
	if len(directed) > 0 {
		kind = domain.CommentDirective
	}

	comment, err := s.store.CreateComment(ctx, store.IssueComment{
		ID:           uuid.NewString(),
		ProjectID:    proj.ID,
		IssueID:      iss.ID,
		AuthorUserID: actorUserID,
		Kind:         kind,
		Body:         body,
		Mentions:     mentions,
		FilePath:     strings.TrimSpace(in.FilePath),
		LineNumber:   in.LineNumber,
	})
	if err != nil {
		return AddCommentResult{}, err
	}
	// Resolve display author name for immediate response & SSE payload.
	if u, err := s.store.GetUserByID(ctx, actorUserID); err == nil {
		comment.AuthorName = u.DisplayName
		comment.AuthorKind = "user"
	}

	var queuedRuns []store.AgentRun
	for _, ag := range directed {
		run, err := s.store.CreateAgentRun(ctx, store.AgentRun{
			ID:            uuid.NewString(),
			ProjectID:     proj.ID,
			IssueID:       iss.ID,
			AgentID:       ag.ID,
			AgentName:     ag.Name,
			Kind:          "directive",
			Status:        "queued",
			Provider:      ag.Provider,
			Model:         ag.Model,
			WorktreePath:  iss.WorktreePath,
			PromptSummary: body,
		})
		if err != nil {
			return AddCommentResult{}, err
		}
		_, _ = s.store.AppendRunEvent(ctx, run.ID, 1, "status", map[string]string{
			"message": fmt.Sprintf("Directive queued for @%s from %s", ag.Handle, comment.AuthorName),
		})
		queuedRuns = append(queuedRuns, run)
		s.bus.Publish(events.Event{Type: "run.queued", ProjectID: proj.ID, EntityID: run.ID, Payload: run})
	}

	s.bus.Publish(events.Event{Type: "comment.created", ProjectID: proj.ID, EntityID: iss.ID, Payload: comment})
	return AddCommentResult{
		Comment:        comment,
		DirectedAgents: directed,
		QueuedRuns:     queuedRuns,
	}, nil
}

// --- Agents ---

type CreateAgentInput struct {
	Name         string            `json:"name"`
	Handle       string            `json:"handle"`
	Provider     string            `json:"provider"`
	Model        string            `json:"model"`
	CLICommand   string            `json:"cli_command"`
	Role         domain.AgentRole  `json:"role"`
	Discipline   domain.Discipline `json:"discipline"`
	EffortTier   string            `json:"effort_tier"`
	AvatarColor  string            `json:"avatar_color"`
	SystemPrompt string            `json:"system_prompt"`
}

func (s *Service) CreateAgent(ctx context.Context, projKeyOrID string, in CreateAgentInput) (store.Agent, error) {
	proj, err := s.store.GetProjectByKeyOrID(ctx, projKeyOrID)
	if err != nil {
		return store.Agent{}, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return store.Agent{}, fmt.Errorf("%w: agent name is required", ErrValidation)
	}
	handle := strings.TrimPrefix(strings.TrimSpace(in.Handle), "@")
	if handle == "" {
		handle = domain.Slugify(name)
	}
	if in.Role != "" && !domain.ValidAgentRole(in.Role) {
		return store.Agent{}, fmt.Errorf("%w: invalid role", ErrValidation)
	}
	if in.Discipline != "" && !domain.ValidDiscipline(in.Discipline) {
		return store.Agent{}, fmt.Errorf("%w: invalid discipline", ErrValidation)
	}
	provider := strings.ToLower(strings.TrimSpace(in.Provider))
	if provider == "" {
		provider = "claude"
	}
	cliCmd := strings.TrimSpace(in.CLICommand)
	if cliCmd == "" {
		cliCmd = defaultCLICommandForProvider(provider)
	}
	if err := validateAgentProviderCommand(provider, cliCmd); err != nil {
		return store.Agent{}, err
	}
	ag, err := s.store.CreateAgent(ctx, store.Agent{
		ID:           uuid.NewString(),
		ProjectID:    proj.ID,
		Name:         name,
		Handle:       handle,
		Provider:     provider,
		Model:        strings.TrimSpace(in.Model),
		CLICommand:   cliCmd,
		Role:         in.Role,
		Discipline:   in.Discipline,
		EffortTier:   strings.TrimSpace(in.EffortTier),
		AvatarColor:  strings.TrimSpace(in.AvatarColor),
		SystemPrompt: in.SystemPrompt,
		Status:       "idle",
		Enabled:      true,
	})
	if err != nil {
		return store.Agent{}, err
	}
	s.bus.Publish(events.Event{Type: "agent.created", ProjectID: proj.ID, EntityID: ag.ID, Payload: ag})
	return ag, nil
}

type UpdateAgentInput struct {
	Name         *string            `json:"name"`
	Handle       *string            `json:"handle"`
	Provider     *string            `json:"provider"`
	Model        *string            `json:"model"`
	CLICommand   *string            `json:"cli_command"`
	Role         *domain.AgentRole  `json:"role"`
	Discipline   *domain.Discipline `json:"discipline"`
	EffortTier   *string            `json:"effort_tier"`
	AvatarColor  *string            `json:"avatar_color"`
	SystemPrompt *string            `json:"system_prompt"`
	Status       *string            `json:"status"`
	Enabled      *bool              `json:"enabled"`
}

func defaultCLICommandForProvider(provider string) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "claude":
		return "claude"
	case "gemini":
		return "gemini"
	case "codex":
		return "codex"
	case "pi":
		return "pi"
	case "agy":
		return "agy"
	default:
		return ""
	}
}

// validateAgentProviderCommand rejects mismatched built-in provider/binary pairs
// (such as provider="gemini" with cli_command="agy") so agents never fail at
// runtime with incompatible CLI flags.
func validateAgentProviderCommand(provider, cliCmd string) error {
	p := strings.ToLower(strings.TrimSpace(provider))
	switch p {
	case "claude", "gemini", "codex", "pi", "agy":
	case "custom", "":
		return nil
	default:
		return fmt.Errorf("%w: unsupported provider %q", ErrValidation, p)
	}
	base := strings.ToLower(strings.TrimSpace(filepath.Base(strings.TrimSpace(cliCmd))))
	switch base {
	case "claude", "gemini", "codex", "pi", "agy":
		if base != p {
			return fmt.Errorf("%w: cli_command %q belongs to provider %q, not %q — set provider to %q or cli_command to %q", ErrValidation, cliCmd, base, p, base, p)
		}
	}
	return nil
}

func (s *Service) UpdateAgent(ctx context.Context, projKeyOrID, agentID string, in UpdateAgentInput) (store.Agent, error) {
	proj, err := s.store.GetProjectByKeyOrID(ctx, projKeyOrID)
	if err != nil {
		return store.Agent{}, err
	}
	agents, err := s.store.ListAgents(ctx, proj.ID)
	if err != nil {
		return store.Agent{}, err
	}
	var target *store.Agent
	for i := range agents {
		if agents[i].ID == agentID {
			target = &agents[i]
			break
		}
	}
	if target == nil {
		return store.Agent{}, store.ErrNotFound
	}

	if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
		target.Name = strings.TrimSpace(*in.Name)
	}
	if in.Handle != nil {
		h := strings.TrimPrefix(strings.TrimSpace(*in.Handle), "@")
		if h != "" {
			target.Handle = h
		}
	}
	oldProvider := target.Provider
	providerChanged := false
	if in.Provider != nil && strings.TrimSpace(*in.Provider) != "" {
		p := strings.ToLower(strings.TrimSpace(*in.Provider))
		switch p {
		case "claude", "gemini", "codex", "pi", "agy", "custom":
		default:
			return store.Agent{}, fmt.Errorf("%w: unsupported provider %q", ErrValidation, p)
		}
		if p != target.Provider {
			providerChanged = true
			target.Provider = p
		}
	}
	if in.Model != nil {
		target.Model = strings.TrimSpace(*in.Model)
	}
	if in.CLICommand != nil {
		cmd := strings.TrimSpace(*in.CLICommand)
		if (cmd == "" || (providerChanged && strings.EqualFold(cmd, defaultCLICommandForProvider(oldProvider)))) && target.Provider != "custom" {
			cmd = defaultCLICommandForProvider(target.Provider)
		}
		target.CLICommand = cmd
	} else if providerChanged {
		if defCmd := defaultCLICommandForProvider(target.Provider); defCmd != "" {
			target.CLICommand = defCmd
		}
	}
	if err := validateAgentProviderCommand(target.Provider, target.CLICommand); err != nil {
		return store.Agent{}, err
	}
	if in.Role != nil {
		if !domain.ValidAgentRole(*in.Role) {
			return store.Agent{}, fmt.Errorf("%w: invalid role", ErrValidation)
		}
		target.Role = *in.Role
	}
	if in.Discipline != nil {
		if !domain.ValidDiscipline(*in.Discipline) {
			return store.Agent{}, fmt.Errorf("%w: invalid discipline", ErrValidation)
		}
		target.Discipline = *in.Discipline
	}
	if in.EffortTier != nil && strings.TrimSpace(*in.EffortTier) != "" {
		target.EffortTier = strings.TrimSpace(*in.EffortTier)
	}
	if in.AvatarColor != nil && strings.TrimSpace(*in.AvatarColor) != "" {
		target.AvatarColor = strings.TrimSpace(*in.AvatarColor)
	}
	if in.SystemPrompt != nil {
		target.SystemPrompt = *in.SystemPrompt
	}
	if in.Status != nil && strings.TrimSpace(*in.Status) != "" {
		target.Status = strings.TrimSpace(*in.Status)
	}
	if in.Enabled != nil {
		target.Enabled = *in.Enabled
	}

	updated, err := s.store.UpdateAgent(ctx, *target)
	if err != nil {
		return store.Agent{}, err
	}
	s.bus.Publish(events.Event{Type: "agent.updated", ProjectID: proj.ID, EntityID: updated.ID, Payload: updated})
	return updated, nil
}

// BulkSwitchAgentProvider switches every agent in a project to provider (and
// optional model), syncing their cli_command to the provider's default binary.
func (s *Service) BulkSwitchAgentProvider(ctx context.Context, projKeyOrID, provider, model string) (int, error) {
	p := strings.ToLower(strings.TrimSpace(provider))
	cliCmd := defaultCLICommandForProvider(p)
	if cliCmd == "" {
		return 0, fmt.Errorf("%w: unsupported provider %q (expected claude, gemini, codex, pi, or agy)", ErrValidation, provider)
	}
	proj, err := s.store.GetProjectByKeyOrID(ctx, projKeyOrID)
	if err != nil {
		return 0, err
	}
	agents, err := s.store.ListAgents(ctx, proj.ID)
	if err != nil {
		return 0, err
	}
	trimmedModel := strings.TrimSpace(model)
	updatedCount := 0
	for _, ag := range agents {
		ag.Provider = p
		ag.CLICommand = cliCmd
		ag.Model = trimmedModel
		if _, err := s.store.UpdateAgent(ctx, ag); err != nil {
			return updatedCount, err
		}
		updatedCount++
	}
	s.bus.Publish(events.Event{Type: "agent.updated", ProjectID: proj.ID, EntityID: proj.ID})
	return updatedCount, nil
}

// MissionControlSnapshot aggregates active, queued, and recent agent runs with
// live telemetry totals for the Factory Floor view.
type MissionControlSnapshot struct {
	ActiveRuns     []store.MissionRun `json:"active_runs"`
	QueuedRuns     []store.MissionRun `json:"queued_runs"`
	RecentRuns     []store.MissionRun `json:"recent_runs"`
	TotalSpendUSD  float64            `json:"total_spend_usd"`
	BudgetLimitUSD float64            `json:"budget_limit_usd"`
	TotalTokensIn  int64              `json:"total_tokens_in"`
	TotalTokensOut int64              `json:"total_tokens_out"`
	MaxConcurrent  int                `json:"max_concurrent_runs"`
}

func (s *Service) GetMissionControl(ctx context.Context, projKeyOrID string, limit int) (MissionControlSnapshot, error) {
	proj, err := s.store.GetProjectByKeyOrID(ctx, projKeyOrID)
	if err != nil {
		return MissionControlSnapshot{}, err
	}
	runs, err := s.store.ListProjectMissionRuns(ctx, proj.ID, limit)
	if err != nil {
		return MissionControlSnapshot{}, err
	}
	totalSpend, _ := s.store.SumProjectSpendUSD(ctx, proj.ID)

	snap := MissionControlSnapshot{
		ActiveRuns:     make([]store.MissionRun, 0),
		QueuedRuns:     make([]store.MissionRun, 0),
		RecentRuns:     make([]store.MissionRun, 0),
		TotalSpendUSD:  totalSpend,
		BudgetLimitUSD: proj.BudgetLimitUSD,
		MaxConcurrent:  proj.MaxConcurrentRuns,
	}

	for _, r := range runs {
		snap.TotalTokensIn += r.TokensIn
		snap.TotalTokensOut += r.TokensOut
		switch r.Status {
		case "running":
			if evs, evErr := s.store.ListRunEvents(ctx, r.ID); evErr == nil {
				if len(evs) > 80 {
					evs = evs[len(evs)-80:]
				}
				r.Events = evs
			}
			snap.ActiveRuns = append(snap.ActiveRuns, r)
		case "queued":
			snap.QueuedRuns = append(snap.QueuedRuns, r)
		default:
			snap.RecentRuns = append(snap.RecentRuns, r)
		}
	}
	return snap, nil
}

func initialsOf(name string) string {
	parts := strings.Fields(name)
	if len(parts) == 0 {
		return "U"
	}
	if len(parts) == 1 {
		r := []rune(parts[0])
		if len(r) >= 2 {
			return strings.ToUpper(string(r[:2]))
		}
		return strings.ToUpper(string(r))
	}
	return strings.ToUpper(string([]rune(parts[0])[0]) + string([]rune(parts[len(parts)-1])[0]))
}
