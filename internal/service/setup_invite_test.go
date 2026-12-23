package service

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/fabianrwx/cadence/internal/store"
)

func TestInitialSetupTokenOneTimeAndRaceSafe(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc := newTestService(t)

	// Regression: a passwordless "local" user (from prior --auth local runs) must
	// NOT suppress initial team setup or lock out creating the first admin!
	if _, err := svc.EnsureLocalUser(ctx); err != nil {
		t.Fatal(err)
	}

	tok, needed, err := svc.EnsureSetupToken(ctx)
	if err != nil || !needed || len(tok) < 32 {
		t.Fatalf("EnsureSetupToken: tok=%q needed=%v err=%v", tok, needed, err)
	}
	if req, err := svc.SetupRequired(ctx); err != nil || !req {
		t.Fatalf("expected SetupRequired=true, got %v err=%v", req, err)
	}

	// Wrong token fails without consuming the setup token.
	if _, _, err := svc.CompleteInitialSetup(ctx, "wrong-token", "alice", "Alice", "a@co.dev", "strong-pass-1", time.Hour); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized for wrong setup token, got %v", err)
	}
	if req, _ := svc.SetupRequired(ctx); !req {
		t.Fatal("failed setup attempt must not deactivate setup token")
	}

	// Concurrent race with the valid token: exactly 1 winner.
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins := 0
	var adminUser store.User
	var adminSess string
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			u, sess, err := svc.CompleteInitialSetup(ctx, tok, fmt.Sprintf("admin%d", idx), "Admin", "admin@co.dev", "strong-pass-123", time.Hour)
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				wins++
				adminUser = u
				adminSess = sess
			}
		}(i)
	}
	wg.Wait()

	if wins != 1 {
		t.Fatalf("expected exactly 1 winner in initial setup race, got %d", wins)
	}
	if adminUser.Role != "admin" {
		t.Fatalf("expected admin role, got %q", adminUser.Role)
	}
	if u, err := svc.ValidateSession(ctx, adminSess); err != nil || u.ID != adminUser.ID {
		t.Fatalf("expected valid session for initial admin, got %+v err=%v", u, err)
	}

	// Setup is permanently closed after first admin creation.
	if req, err := svc.SetupRequired(ctx); err != nil || req {
		t.Fatalf("expected SetupRequired=false after setup, got %v err=%v", req, err)
	}
	if _, _, err := svc.CompleteInitialSetup(ctx, tok, "bob", "Bob", "", "strong-pass-123", time.Hour); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden on setup token replay, got %v", err)
	}
	if _, needed2, err := svc.EnsureSetupToken(ctx); err != nil || needed2 {
		t.Fatalf("EnsureSetupToken should not trigger once a user exists: needed=%v err=%v", needed2, err)
	}
}

func TestTeamInvitesRBACSingleUseAndSessionRevocation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc := newTestService(t)

	setupTok, _, err := svc.EnsureSetupToken(ctx)
	if err != nil {
		t.Fatal(err)
	}
	admin, _, err := svc.CompleteInitialSetup(ctx, setupTok, "owner", "Owner", "owner@co.dev", "owner-pass-123", time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	// Admin creates single-use member invite.
	inv, rawInvite, err := svc.CreateInvite(ctx, admin, "dev@co.dev", "member", 24*time.Hour)
	if err != nil || inv.Role != "member" || rawInvite == "" {
		t.Fatalf("CreateInvite: inv=%+v tok=%q err=%v", inv, rawInvite, err)
	}

	// InspectInvite succeeds before use.
	meta, err := svc.InspectInvite(ctx, rawInvite)
	if err != nil || meta.Email != "dev@co.dev" || meta.Role != "member" {
		t.Fatalf("InspectInvite: %+v err=%v", meta, err)
	}

	// Duplicate username fails with ErrConflict and MUST NOT consume the invite.
	if _, _, err := svc.AcceptInvite(ctx, rawInvite, "owner", "Dup", "", "member-pass-123", time.Hour); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("expected ErrConflict for duplicate username, got %v", err)
	}

	// Concurrent accept race on the same invite token: exactly 1 winner.
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins := 0
	var member store.User
	var memberSess string
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			u, sess, err := svc.AcceptInvite(ctx, rawInvite, fmt.Sprintf("dev%d", idx), "Dev", "", "member-pass-123", time.Hour)
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				wins++
				member = u
				memberSess = sess
			}
		}(i)
	}
	wg.Wait()

	if wins != 1 {
		t.Fatalf("expected exactly 1 winner in invite accept race, got %d", wins)
	}
	if member.Role != "member" || member.Email != "dev@co.dev" {
		t.Fatalf("unexpected invited member: %+v", member)
	}

	// Replaying used invite fails.
	if _, _, err := svc.AcceptInvite(ctx, rawInvite, "late", "Late", "", "late-pass-123", time.Hour); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized on used invite replay, got %v", err)
	}

	// Member cannot create invites, list users, or delete users.
	if _, _, err := svc.CreateInvite(ctx, member, "", "admin", time.Hour); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for member CreateInvite, got %v", err)
	}
	if _, err := svc.ListUsers(ctx, member); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for member ListUsers, got %v", err)
	}
	if err := svc.DeleteUser(ctx, member, admin.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for member DeleteUser, got %v", err)
	}

	// Admin cannot delete themselves.
	if err := svc.DeleteUser(ctx, admin, admin.ID); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation when admin tries self-delete, got %v", err)
	}

	// Deleting member cascades and invalidates their active session.
	if err := svc.DeleteUser(ctx, admin, member.ID); err != nil {
		t.Fatalf("DeleteUser: %v", err)
	}
	if _, err := svc.ValidateSession(ctx, memberSess); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected deleted user session to be invalid, got %v", err)
	}

	// Revoking a pending invite prevents acceptance.
	inv2, raw2, err := svc.CreateInvite(ctx, admin, "", "member", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.RevokeInvite(ctx, admin, inv2.ID); err != nil {
		t.Fatalf("RevokeInvite: %v", err)
	}
	if _, _, err := svc.AcceptInvite(ctx, raw2, "revoked", "Revoked", "", "pass-123456", time.Hour); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized on revoked invite, got %v", err)
	}
}

func TestPasswordChangeResetRoleGuardAndAgentBulkSwitch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc := newTestService(t)

	admin, err := svc.RegisterUser(ctx, "admin", "Admin", "a@co.dev", "admin-pass-123", "admin")
	if err != nil {
		t.Fatal(err)
	}
	member, err := svc.RegisterUser(ctx, "dev", "Dev", "d@co.dev", "dev-pass-1234", "member")
	if err != nil {
		t.Fatal(err)
	}

	// Cannot demote the last admin.
	if _, err := svc.AdminUpdateUserRole(ctx, admin, admin.ID, "member"); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation demoting last admin, got %v", err)
	}

	// Member creates 2 sessions, changes own password -> current session stays valid, other session revoked.
	_, sessKeep, err := svc.Login(ctx, "dev", "dev-pass-1234", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	_, sessOther, err := svc.Login(ctx, "dev", "dev-pass-1234", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.ChangeOwnPassword(ctx, member, "wrong-current", "new-pass-5678", sessKeep); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized for wrong current password, got %v", err)
	}
	if err := svc.ChangeOwnPassword(ctx, member, "dev-pass-1234", "new-pass-5678", sessKeep); err != nil {
		t.Fatalf("ChangeOwnPassword failed: %v", err)
	}
	if _, err := svc.ValidateSession(ctx, sessKeep); err != nil {
		t.Fatalf("expected current session to remain valid after self password change: %v", err)
	}
	if _, err := svc.ValidateSession(ctx, sessOther); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected other session to be revoked, got %v", err)
	}

	// Admin resets member password -> revokes ALL member sessions including sessKeep.
	if err := svc.AdminResetUserPassword(ctx, member, admin.ID, "hijack-pass-999"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for member resetting admin password, got %v", err)
	}
	if err := svc.AdminResetUserPassword(ctx, admin, member.ID, "reset-pass-9999"); err != nil {
		t.Fatalf("AdminResetUserPassword failed: %v", err)
	}
	if _, err := svc.ValidateSession(ctx, sessKeep); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected sessKeep revoked after admin reset, got %v", err)
	}
	if _, _, err := svc.Login(ctx, "dev", "reset-pass-9999", time.Hour); err != nil {
		t.Fatalf("expected login with reset password to succeed: %v", err)
	}

	// Project agents: UpdateAgent auto-syncs cli_command + BulkSwitchAgentProvider switches all agents.
	proj, err := svc.CreateProject(ctx, CreateProjectInput{Key: "FLT", Name: "Fleet", SeedStarterAgents: true})
	if err != nil {
		t.Fatal(err)
	}
	agents, err := svc.Store().ListAgents(ctx, proj.ID)
	if err != nil || len(agents) < 4 {
		t.Fatalf("expected seeded agents, got %d err=%v", len(agents), err)
	}
	piProv := "pi"
	piModel := "claude-sonnet-4-5"
	upd, err := svc.UpdateAgent(ctx, proj.Key, agents[0].ID, UpdateAgentInput{Provider: &piProv, Model: &piModel})
	if err != nil || upd.Provider != "pi" || upd.CLICommand != "pi" || upd.Model != piModel {
		t.Fatalf("unexpected UpdateAgent result: %+v err=%v", upd, err)
	}

	count, err := svc.BulkSwitchAgentProvider(ctx, proj.Key, "gemini", "gemini-2.5-pro")
	if err != nil || count != len(agents) {
		t.Fatalf("BulkSwitchAgentProvider: count=%d err=%v", count, err)
	}
	after, _ := svc.Store().ListAgents(ctx, proj.ID)
	for _, a := range after {
		if a.Provider != "gemini" || a.CLICommand != "gemini" || a.Model != "gemini-2.5-pro" {
			t.Fatalf("expected all agents switched to gemini, got %+v", a)
		}
	}

	// Mismatched built-in provider + cli_command (e.g. gemini + agy) must be rejected cleanly.
	if _, err := svc.CreateAgent(ctx, proj.Key, CreateAgentInput{
		Name:       "Bad Bot",
		Provider:   "gemini",
		CLICommand: "agy",
	}); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for mismatched provider/cli_command on create, got %v", err)
	}
	badCmd := "agy"
	if _, err := svc.UpdateAgent(ctx, proj.Key, after[0].ID, UpdateAgentInput{CLICommand: &badCmd}); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for mismatched provider/cli_command on update, got %v", err)
	}
	// Switching provider while client still passes old provider's default cli_command auto-syncs cleanly.
	agyProv := "agy"
	oldGemCmd := "gemini"
	synced, err := svc.UpdateAgent(ctx, proj.Key, after[0].ID, UpdateAgentInput{Provider: &agyProv, CLICommand: &oldGemCmd})
	if err != nil || synced.Provider != "agy" || synced.CLICommand != "agy" {
		t.Fatalf("expected auto-synced cli_command on provider switch, got %+v err=%v", synced, err)
	}
}
