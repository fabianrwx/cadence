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
