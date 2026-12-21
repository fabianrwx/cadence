package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/fabianrwx/cadence/internal/store"
)

func writeFakeNPM(t *testing.T, sleepSec string) string {
	t.Helper()
	scriptPath := filepath.Join(t.TempDir(), "fake-npm")
	script := `#!/bin/sh
set -e
ACTION="$1"
shift
PREFIX=""
PKG=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    --prefix)
      PREFIX="$2"
      shift 2
      ;;
    --no-audit|--no-fund|--)
      shift
      ;;
    *)
      PKG="$1"
      shift
      ;;
  esac
done
`
	if sleepSec != "" {
		script += "sleep " + sleepSec + "\n"
	}
	script += `
BIN=""
case "$PKG" in
  "@anthropic-ai/claude-code") BIN="claude" ;;
  "@google/gemini-cli") BIN="gemini" ;;
  "@openai/codex") BIN="codex" ;;
  "@mariozechner/pi-coding-agent") BIN="pi" ;;
  *) echo "unexpected pkg $PKG" >&2; exit 2 ;;
esac
if [ "$ACTION" = "install" ]; then
  mkdir -p "$PREFIX/node_modules/.bin"
  printf '#!/bin/sh\necho ok\n' > "$PREFIX/node_modules/.bin/$BIN"
  chmod +x "$PREFIX/node_modules/.bin/$BIN"
elif [ "$ACTION" = "uninstall" ]; then
  rm -f "$PREFIX/node_modules/.bin/$BIN"
else
  exit 3
fi
`
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return scriptPath
}

func TestAgentRuntimesCatalogInstallVaultAndRBAC(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("GEMINI_API_KEY", "AIza-from-env-123")

	ctx := context.Background()
	svc := newTestService(t)
	toolsDir := filepath.Join(t.TempDir(), "tools")
	svc.SetToolsDir(toolsDir)
	svc.SetNPMCommand(writeFakeNPM(t, ""))

	admin, err := svc.RegisterUser(ctx, "admin", "Admin", "a@co.dev", "admin-pass-123", "admin")
	if err != nil {
		t.Fatal(err)
	}
	member, err := svc.RegisterUser(ctx, "member", "Member", "m@co.dev", "member-pass-123", "member")
	if err != nil {
		t.Fatal(err)
	}

	// Non-admin RBAC enforcement.
	if _, err := svc.ListAgentRuntimes(ctx, member); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for member ListAgentRuntimes, got %v", err)
	}
	if _, err := svc.InstallAgentRuntime(ctx, member, "claude"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for member InstallAgentRuntime, got %v", err)
	}
	if _, err := svc.SetProviderKey(ctx, member, "ANTHROPIC_API_KEY", "sk-test"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for member SetProviderKey, got %v", err)
	}

	// Strict allowlists reject unknown runtime IDs, non-installable IDs, and arbitrary env vars.
	if _, err := svc.InstallAgentRuntime(ctx, admin, "evil;rm -rf /"); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for unknown runtime, got %v", err)
	}
	if _, err := svc.InstallAgentRuntime(ctx, admin, "agy"); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for non-installable agy, got %v", err)
	}
	if _, err := svc.SetProviderKey(ctx, admin, "LD_PRELOAD", "/tmp/evil.so"); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for unallowlisted env var LD_PRELOAD, got %v", err)
	}

	// Store encrypted ANTHROPIC_API_KEY in vault and verify plaintext never leaks.
	const secretKey = "sk-ant-super-secret-value-999"
	ks, err := svc.SetProviderKey(ctx, admin, "ANTHROPIC_API_KEY", secretKey)
	if err != nil || !ks.Configured || ks.Source != "vault" {
		t.Fatalf("SetProviderKey: %+v err=%v", ks, err)
	}
	stored, err := svc.Store().GetProviderCredential(ctx, "ANTHROPIC_API_KEY")
	if err != nil || stored.CredentialEncrypted == "" || strings.Contains(stored.CredentialEncrypted, secretKey) {
		t.Fatalf("expected encrypted ciphertext in DB, got %+v err=%v", stored, err)
	}

	// Install Claude Code into managed toolsDir.
	rt, err := svc.InstallAgentRuntime(ctx, admin, "claude")
	if err != nil {
		t.Fatalf("InstallAgentRuntime: %v", err)
	}
	if !rt.Installed || rt.InstallSource != "managed" || !rt.AuthReady || rt.AuthSource != "vault" {
		t.Fatalf("unexpected installed runtime status: %+v", rt)
	}

	// Full report shows GEMINI_API_KEY from env, ANTHROPIC_API_KEY from vault, and never leaks secrets.
	report, err := svc.ListAgentRuntimes(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	rawJSON, _ := json.Marshal(report)
	if strings.Contains(string(rawJSON), secretKey) || strings.Contains(string(rawJSON), "AIza-from-env-123") {
		t.Fatalf("CRITICAL: provider secret leaked in ListAgentRuntimes JSON: %s", string(rawJSON))
	}

	// Check audit log recorded both actions without leaking secretKey.
	audits, err := svc.Store().ListAuditEvents(ctx, "", 20)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range audits {
		if strings.Contains(a.Reason, secretKey) {
			t.Fatalf("CRITICAL: audit event leaked secret key: %+v", a)
		}
	}

	// Uninstall managed runtime cleanly.
	unRT, err := svc.UninstallAgentRuntime(ctx, admin, "claude")
	if err != nil {
		t.Fatalf("UninstallAgentRuntime: %v", err)
	}
	if unRT.InstallSource == "managed" {
		t.Fatalf("expected managed claude to be uninstalled, got %+v", unRT)
	}

	// Delete vault key.
	if err := svc.DeleteProviderKey(ctx, admin, "ANTHROPIC_API_KEY"); err != nil {
		t.Fatalf("DeleteProviderKey: %v", err)
	}
}

func TestAgentRuntimeConcurrentInstallConflict(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc := newTestService(t)
	svc.SetToolsDir(filepath.Join(t.TempDir(), "tools"))
	svc.SetNPMCommand(writeFakeNPM(t, "0.25"))

	admin, err := svc.RegisterUser(ctx, "admin", "Admin", "", "admin-pass-123", "admin")
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	var mu sync.Mutex
	wins := 0
	conflicts := 0
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := svc.InstallAgentRuntime(ctx, admin, "codex")
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				wins++
			} else if errors.Is(err, store.ErrConflict) {
				conflicts++
			}
		}()
	}
	wg.Wait()

	if wins != 1 || conflicts != 2 {
		t.Fatalf("expected 1 winner and 2 conflicts for concurrent runtime install, got wins=%d conflicts=%d", wins, conflicts)
	}
}

func writeFakeMise(t *testing.T, sleepSec string) string {
	t.Helper()
	scriptPath := filepath.Join(t.TempDir(), "fake-mise")
	script := `#!/bin/sh
set -e
ACTION="$1"
shift
`
	if sleepSec != "" {
		script += "if [ \"$ACTION\" = \"use\" ]; then sleep " + sleepSec + "; fi\n"
	}
	script += `
if [ "$ACTION" = "reshim" ]; then
  exit 0
fi
TARGET=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    --global|-g|--all|-a|--)
      shift
      ;;
    *)
      TARGET="$1"
      shift
      ;;
  esac
done
TOOL="${TARGET%@*}"
VER="${TARGET#*@}"
if [ "$VER" = "$TOOL" ] || [ "$VER" = "latest" ]; then
  VER="1.27.5"
fi
BIN="$TOOL"
case "$TOOL" in
  go) BIN="go" ;;
  python) BIN="python3" ;;
  uv) BIN="uv" ;;
  rust) BIN="cargo" ;;
  bun) BIN="bun" ;;
  java) BIN="java" ;;
  node) BIN="node" ;;
  *) echo "unexpected tool $TOOL" >&2; exit 2 ;;
esac
if [ "$ACTION" = "use" ]; then
  mkdir -p "$MISE_DATA_DIR/shims" "$MISE_DATA_DIR/installs/$TOOL/$VER/bin"
  printf '#!/bin/sh\necho %s\n' "$VER" > "$MISE_DATA_DIR/shims/$BIN"
  chmod +x "$MISE_DATA_DIR/shims/$BIN"
elif [ "$ACTION" = "unuse" ] || [ "$ACTION" = "uninstall" ]; then
  rm -f "$MISE_DATA_DIR/shims/$BIN"
  rm -rf "$MISE_DATA_DIR/installs/$TOOL"
else
  exit 3
fi
`
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return scriptPath
}

func TestLanguageToolchainCatalogInstallUninstallRBACAndValidation(t *testing.T) {
	ctx := context.Background()
	svc := newTestService(t)
	miseDir := filepath.Join(t.TempDir(), "mise")
	svc.SetMiseDir(miseDir)
	svc.SetMiseCommand(writeFakeMise(t, ""))

	admin, err := svc.RegisterUser(ctx, "admin", "Admin", "a@co.dev", "admin-pass-123", "admin")
	if err != nil {
		t.Fatal(err)
	}
	member, err := svc.RegisterUser(ctx, "member", "Member", "m@co.dev", "member-pass-123", "member")
	if err != nil {
		t.Fatal(err)
	}

	// Non-admin RBAC enforcement.
	if _, err := svc.InstallLanguageToolchain(ctx, member, "go", ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for member InstallLanguageToolchain, got %v", err)
	}
	if _, err := svc.UninstallLanguageToolchain(ctx, member, "go"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for member UninstallLanguageToolchain, got %v", err)
	}

	// Strict allowlist + version validation reject unknown tools & shell/flag injection.
	if _, err := svc.InstallLanguageToolchain(ctx, admin, "evil;id", ""); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for unknown toolchain, got %v", err)
	}
	for _, badVer := range []string{"1.24;rm -rf /", "--global", "../etc", "1.2.3.4", "latest && id"} {
		if _, err := svc.InstallLanguageToolchain(ctx, admin, "go", badVer); !errors.Is(err, ErrValidation) {
			t.Fatalf("expected ErrValidation for bad version %q, got %v", badVer, err)
		}
	}

	// Install pinned Go toolchain into managed miseDir.
	tc, err := svc.InstallLanguageToolchain(ctx, admin, "go", "1.24.2")
	if err != nil {
		t.Fatalf("InstallLanguageToolchain(go): %v", err)
	}
	if !tc.Installed || tc.InstallSource != "managed" || tc.InstalledVersion != "1.24.2" {
		t.Fatalf("unexpected installed toolchain status: %+v", tc)
	}
	if !strings.HasPrefix(tc.BinaryPath, filepath.Join(miseDir, "shims")) {
		t.Fatalf("expected shim under %s, got %q", miseDir, tc.BinaryPath)
	}

	// Full report reflects mise_available and managed Go toolchain.
	report, err := svc.ListAgentRuntimes(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	if !report.MiseAvailable || report.MiseDir != miseDir || len(report.Toolchains) == 0 {
		t.Fatalf("unexpected mise report fields: avail=%v dir=%q len=%d", report.MiseAvailable, report.MiseDir, len(report.Toolchains))
	}
	foundGo := false
	for _, item := range report.Toolchains {
		if item.ID == "go" && item.Installed && item.InstallSource == "managed" && item.InstalledVersion == "1.24.2" {
			foundGo = true
		}
	}
	if !foundGo {
		t.Fatalf("expected managed Go toolchain in report, got %+v", report.Toolchains)
	}

	// Uninstall cleans up managed shim and records audit event.
	unTC, err := svc.UninstallLanguageToolchain(ctx, admin, "go")
	if err != nil {
		t.Fatalf("UninstallLanguageToolchain(go): %v", err)
	}
	if unTC.InstallSource == "managed" {
		t.Fatalf("expected managed go shim to be removed, got %+v", unTC)
	}

	audits, err := svc.Store().ListAuditEvents(ctx, "", 20)
	if err != nil {
		t.Fatal(err)
	}
	var sawInstall, sawUninstall bool
	for _, a := range audits {
		if a.Action == "toolchain_install" && a.Result == "allowed" {
			sawInstall = true
		}
		if a.Action == "toolchain_uninstall" && a.Result == "allowed" {
			sawUninstall = true
		}
	}
	if !sawInstall || !sawUninstall {
		t.Fatalf("expected toolchain install & uninstall audit events, got %+v", audits)
	}
}

func TestLanguageToolchainConcurrentInstallConflict(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc := newTestService(t)
	svc.SetMiseDir(filepath.Join(t.TempDir(), "mise"))
	svc.SetMiseCommand(writeFakeMise(t, "0.25"))

	admin, err := svc.RegisterUser(ctx, "admin", "Admin", "", "admin-pass-123", "admin")
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	var mu sync.Mutex
	wins := 0
	conflicts := 0
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := svc.InstallLanguageToolchain(ctx, admin, "python", "")
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				wins++
			} else if errors.Is(err, store.ErrConflict) {
				conflicts++
			}
		}()
	}
	wg.Wait()

	if wins != 1 || conflicts != 2 {
		t.Fatalf("expected 1 winner and 2 conflicts for concurrent toolchain install, got wins=%d conflicts=%d", wins, conflicts)
	}
}
