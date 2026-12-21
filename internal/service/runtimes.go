package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/fabianrwx/cadence/internal/secret"
	"github.com/fabianrwx/cadence/internal/store"
)

// AgentRuntimeSpec defines one hardcoded, allowlisted coding agent CLI that
// Cadence can detect and (when Installable is true) install into <data-dir>/tools.
type AgentRuntimeSpec struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Description     string   `json:"description"`
	Binary          string   `json:"binary"`
	NPMPackage      string   `json:"npm_package,omitempty"`
	Installable     bool     `json:"installable"`
	RequiredEnvVars []string `json:"required_env_vars"`
	AnyEnvVar       bool     `json:"any_env_var"`
	DocsHint        string   `json:"docs_hint"`
}

// ProviderKeySpec defines one allowlisted LLM API key env var.
type ProviderKeySpec struct {
	EnvVar string `json:"env_var"`
	Label  string `json:"label"`
	Hint   string `json:"hint"`
}

// ProviderKeyStatus reports whether a provider key is configured via container
// env vars or Cadence's AES-256-GCM encrypted vault (never exposing secret values).
type ProviderKeyStatus struct {
	EnvVar     string `json:"env_var"`
	Label      string `json:"label"`
	Hint       string `json:"hint"`
	Source     string `json:"source"` // "env" | "vault" | "missing"
	Configured bool   `json:"configured"`
	UpdatedAt  string `json:"updated_at,omitempty"`
}

// AgentRuntimeStatus combines static catalog metadata with live binary and
// credential readiness detection.
type AgentRuntimeStatus struct {
	AgentRuntimeSpec
	Installed     bool   `json:"installed"`
	InstallSource string `json:"install_source,omitempty"` // "managed" | "path" | ""
	BinaryPath    string `json:"binary_path,omitempty"`
	AuthReady     bool   `json:"auth_ready"`
	AuthSource    string `json:"auth_source"` // "env" | "vault" | "local_auth" | "missing"
}

// LanguageToolchainSpec defines one hardcoded, allowlisted language/build
// toolchain that Cadence can detect and install into persistent <data-dir>/mise
// storage via mise so cloned repositories can build and run tests.
type LanguageToolchainSpec struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Description    string `json:"description"`
	Binary         string `json:"binary"`
	MiseTool       string `json:"mise_tool"`
	DefaultVersion string `json:"default_version"`
}

// LanguageToolchainStatus combines catalog metadata with live binary/shim detection.
type LanguageToolchainStatus struct {
	LanguageToolchainSpec
	Installed        bool   `json:"installed"`
	InstallSource    string `json:"install_source,omitempty"` // "managed" | "path" | ""
	InstalledVersion string `json:"installed_version,omitempty"`
	BinaryPath       string `json:"binary_path,omitempty"`
}

// AgentRuntimesReport is the admin-facing snapshot returned by GET /api/system/agent-runtimes.
type AgentRuntimesReport struct {
	ToolsDir      string                    `json:"tools_dir"`
	NPMAvailable  bool                      `json:"npm_available"`
	MiseDir       string                    `json:"mise_dir"`
	MiseAvailable bool                      `json:"mise_available"`
	Runtimes      []AgentRuntimeStatus      `json:"runtimes"`
	Toolchains    []LanguageToolchainStatus `json:"toolchains"`
	ProviderKeys  []ProviderKeyStatus       `json:"provider_keys"`
}

var agentRuntimeCatalog = []AgentRuntimeSpec{
	{
		ID:              "claude",
		Name:            "Claude Code",
		Description:     "Anthropic's agentic coding CLI with stream-json output and native MCP support.",
		Binary:          "claude",
		NPMPackage:      "@anthropic-ai/claude-code",
		Installable:     true,
		RequiredEnvVars: []string{"ANTHROPIC_API_KEY"},
		DocsHint:        "Set ANTHROPIC_API_KEY in container env vars or save it in Cadence's encrypted vault.",
	},
	{
		ID:              "gemini",
		Name:            "Gemini CLI",
		Description:     "Google's headless Gemini coding CLI with stream-json output.",
		Binary:          "gemini",
		NPMPackage:      "@google/gemini-cli",
		Installable:     true,
		RequiredEnvVars: []string{"GEMINI_API_KEY"},
		DocsHint:        "Set GEMINI_API_KEY in container env vars or save it in Cadence's encrypted vault.",
	},
	{
		ID:              "codex",
		Name:            "OpenAI Codex CLI",
		Description:     "OpenAI's autonomous coding CLI (codex exec --json --full-auto).",
		Binary:          "codex",
		NPMPackage:      "@openai/codex",
		Installable:     true,
		RequiredEnvVars: []string{"OPENAI_API_KEY"},
		DocsHint:        "Set OPENAI_API_KEY in container env vars or save it in Cadence's encrypted vault.",
	},
	{
		ID:              "pi",
		Name:            "Pi Coding Agent",
		Description:     "Lightweight multi-provider coding CLI supporting Anthropic, OpenAI, and Gemini models.",
		Binary:          "pi",
		NPMPackage:      "@mariozechner/pi-coding-agent",
		Installable:     true,
		RequiredEnvVars: []string{"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "GEMINI_API_KEY"},
		AnyEnvVar:       true,
		DocsHint:        "Configure at least one of ANTHROPIC_API_KEY, OPENAI_API_KEY, or GEMINI_API_KEY.",
	},
	{
		ID:              "agy",
		Name:            "Antigravity CLI",
		Description:     "Google Antigravity CLI (auto-detected when installed on the host PATH).",
		Binary:          "agy",
		Installable:     false,
		RequiredEnvVars: []string{},
		DocsHint:        "Install locally on your workstation and sign in with your Antigravity account.",
	},
}

var languageToolchainCatalog = []LanguageToolchainSpec{
	{
		ID:             "go",
		Name:           "Go",
		Description:    "Go compiler & toolchain (go build, go test, go vet) for Go repositories.",
		Binary:         "go",
		MiseTool:       "go",
		DefaultVersion: "latest",
	},
	{
		ID:             "python",
		Name:           "Python",
		Description:    "Python 3 runtime and pip for backend services, scripts, and pytest suites.",
		Binary:         "python3",
		MiseTool:       "python",
		DefaultVersion: "latest",
	},
	{
		ID:             "uv",
		Name:           "uv (Python)",
		Description:    "Fast Python package & virtualenv manager (uv sync, uv run pytest).",
		Binary:         "uv",
		MiseTool:       "uv",
		DefaultVersion: "latest",
	},
	{
		ID:             "rust",
		Name:           "Rust",
		Description:    "Rust toolchain (cargo, rustc) for Rust binaries, libraries, and cargo test.",
		Binary:         "cargo",
		MiseTool:       "rust",
		DefaultVersion: "latest",
	},
	{
		ID:             "bun",
		Name:           "Bun",
		Description:    "Fast all-in-one JavaScript/TypeScript runtime, package manager, and test runner.",
		Binary:         "bun",
		MiseTool:       "bun",
		DefaultVersion: "latest",
	},
	{
		ID:             "java",
		Name:           "Java (JDK)",
		Description:    "Temurin OpenJDK for Maven, Gradle, and JVM services.",
		Binary:         "java",
		MiseTool:       "java",
		DefaultVersion: "temurin-21",
	},
	{
		ID:             "node",
		Name:           "Node.js",
		Description:    "Node.js LTS & npm (pre-installed in the official Cadence Docker image).",
		Binary:         "node",
		MiseTool:       "node",
		DefaultVersion: "22",
	},
}

var validToolchainVersionRe = regexp.MustCompile(`^(latest|lts|[a-z]+-[0-9]+(\.[0-9]+){0,2}|[0-9]+(\.[0-9]+){0,2})$`)

var allowedProviderKeys = []ProviderKeySpec{
	{EnvVar: "ANTHROPIC_API_KEY", Label: "Anthropic (Claude / Pi)", Hint: "sk-ant-..."},
	{EnvVar: "GEMINI_API_KEY", Label: "Google Gemini (Gemini CLI / Pi)", Hint: "AIza..."},
	{EnvVar: "OPENAI_API_KEY", Label: "OpenAI (Codex / Pi)", Hint: "sk-..."},
}

func lookupRuntimeSpec(id string) (AgentRuntimeSpec, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, r := range agentRuntimeCatalog {
		if r.ID == id {
			return r, true
		}
	}
	return AgentRuntimeSpec{}, false
}

func lookupToolchainSpec(id string) (LanguageToolchainSpec, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, tc := range languageToolchainCatalog {
		if tc.ID == id {
			return tc, true
		}
	}
	return LanguageToolchainSpec{}, false
}

func lookupProviderKeySpec(envVar string) (ProviderKeySpec, bool) {
	envVar = strings.ToUpper(strings.TrimSpace(envVar))
	for _, k := range allowedProviderKeys {
		if k.EnvVar == envVar {
			return k, true
		}
	}
	return ProviderKeySpec{}, false
}

// SetToolsDir configures the persistent directory (<data-dir>/tools) where
// Cadence installs managed agent CLIs so they survive container redeploys.
func (s *Service) SetToolsDir(dir string) {
	s.toolsDir = strings.TrimSpace(dir)
}

func (s *Service) ToolsDir() string { return s.toolsDir }

// SetMiseDir configures the persistent directory (<data-dir>/mise) where
// Cadence installs managed language toolchains via mise so they survive
// container restarts and redeploys.
func (s *Service) SetMiseDir(dir string) {
	s.miseDir = strings.TrimSpace(dir)
}

func (s *Service) MiseDir() string { return s.miseDir }

// SetNPMCommand overrides the npm executable path (primarily for deterministic tests).
func (s *Service) SetNPMCommand(bin string) {
	s.npmCommand = strings.TrimSpace(bin)
}

// SetMiseCommand overrides the mise executable path (primarily for deterministic tests).
func (s *Service) SetMiseCommand(bin string) {
	s.miseCommand = strings.TrimSpace(bin)
}

func (s *Service) npmBinary() string {
	if s.npmCommand != "" {
		return s.npmCommand
	}
	return "npm"
}

func (s *Service) miseBinary() string {
	if s.miseCommand != "" {
		return s.miseCommand
	}
	return "mise"
}

func (s *Service) miseShimsDir() string {
	if s.miseDir == "" {
		return ""
	}
	return filepath.Join(s.miseDir, "shims")
}

func (s *Service) detectManagedMiseVersion(miseTool string) string {
	if s.miseDir == "" {
		return ""
	}
	entries, err := os.ReadDir(filepath.Join(s.miseDir, "installs", miseTool))
	if err != nil {
		return ""
	}
	var versions []string
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || strings.HasPrefix(name, ".") || name == "latest" {
			continue
		}
		versions = append(versions, name)
	}
	if len(versions) == 0 {
		return ""
	}
	sort.Strings(versions)
	return versions[len(versions)-1]
}

func (s *Service) buildToolchainStatus(spec LanguageToolchainSpec) LanguageToolchainStatus {
	st := LanguageToolchainStatus{LanguageToolchainSpec: spec}
	if shimsDir := s.miseShimsDir(); shimsDir != "" {
		candidate := filepath.Join(shimsDir, spec.Binary)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			st.Installed = true
			st.InstallSource = "managed"
			st.BinaryPath = candidate
			st.InstalledVersion = s.detectManagedMiseVersion(spec.MiseTool)
			return st
		}
	}
	if p, err := exec.LookPath(spec.Binary); err == nil && p != "" {
		st.Installed = true
		st.InstallSource = "path"
		st.BinaryPath = p
	}
	return st
}

func (s *Service) toolsBinDir() string {
	if s.toolsDir == "" {
		return ""
	}
	return filepath.Join(s.toolsDir, "node_modules", ".bin")
}

func (s *Service) detectBinary(binary string) (installed bool, source, binPath string) {
	if binDir := s.toolsBinDir(); binDir != "" {
		candidate := filepath.Join(binDir, binary)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return true, "managed", candidate
		}
	}
	if p, err := exec.LookPath(binary); err == nil && p != "" {
		return true, "path", p
	}
	return false, "", ""
}

func (s *Service) buildProviderKeyStatuses(ctx context.Context) ([]ProviderKeyStatus, map[string]ProviderKeyStatus, error) {
	creds, err := s.store.ListProviderCredentials(ctx)
	if err != nil {
		return nil, nil, err
	}
	vaultMap := make(map[string]store.ProviderCredential, len(creds))
	for _, c := range creds {
		if c.CredentialEncrypted != "" {
			vaultMap[c.EnvVar] = c
		}
	}

	out := make([]ProviderKeyStatus, 0, len(allowedProviderKeys))
	byEnv := make(map[string]ProviderKeyStatus, len(allowedProviderKeys))
	for _, spec := range allowedProviderKeys {
		st := ProviderKeyStatus{
			EnvVar: spec.EnvVar,
			Label:  spec.Label,
			Hint:   spec.Hint,
			Source: "missing",
		}
		if strings.TrimSpace(os.Getenv(spec.EnvVar)) != "" {
			st.Source = "env"
			st.Configured = true
		} else if vc, ok := vaultMap[spec.EnvVar]; ok {
			st.Source = "vault"
			st.Configured = true
			st.UpdatedAt = vc.UpdatedAt
		}
		out = append(out, st)
		byEnv[spec.EnvVar] = st
	}
	return out, byEnv, nil
}

func (s *Service) buildRuntimeStatus(spec AgentRuntimeSpec, keyMap map[string]ProviderKeyStatus) AgentRuntimeStatus {
	installed, src, binPath := s.detectBinary(spec.Binary)
	st := AgentRuntimeStatus{
		AgentRuntimeSpec: spec,
		Installed:        installed,
		InstallSource:    src,
		BinaryPath:       binPath,
		AuthSource:       "missing",
	}
	if len(spec.RequiredEnvVars) == 0 {
		if installed {
			st.AuthReady = true
			st.AuthSource = "local_auth"
		}
		return st
	}
	if spec.AnyEnvVar {
		for _, envVar := range spec.RequiredEnvVars {
			if ks, ok := keyMap[envVar]; ok && ks.Configured {
				st.AuthReady = true
				st.AuthSource = ks.Source
				if ks.Source == "env" {
					break
				}
			}
		}
		return st
	}

	allReady := true
	sawVault := false
	for _, envVar := range spec.RequiredEnvVars {
		ks, ok := keyMap[envVar]
		if !ok || !ks.Configured {
			allReady = false
			break
		}
		if ks.Source == "vault" {
			sawVault = true
		}
	}
	if allReady {
		st.AuthReady = true
		if sawVault {
			st.AuthSource = "vault"
		} else {
			st.AuthSource = "env"
		}
	}
	return st
}

// ListAgentRuntimes inspects installed agent CLIs and configured LLM provider
// credentials (admin-only).
func (s *Service) ListAgentRuntimes(ctx context.Context, actor store.User) (AgentRuntimesReport, error) {
	if actor.Role != "admin" {
		return AgentRuntimesReport{}, fmt.Errorf("%w: admin role required", ErrForbidden)
	}
	keys, keyMap, err := s.buildProviderKeyStatuses(ctx)
	if err != nil {
		return AgentRuntimesReport{}, err
	}
	runtimes := make([]AgentRuntimeStatus, 0, len(agentRuntimeCatalog))
	for _, spec := range agentRuntimeCatalog {
		runtimes = append(runtimes, s.buildRuntimeStatus(spec, keyMap))
	}
	toolchains := make([]LanguageToolchainStatus, 0, len(languageToolchainCatalog))
	for _, spec := range languageToolchainCatalog {
		toolchains = append(toolchains, s.buildToolchainStatus(spec))
	}
	_, npmErr := exec.LookPath(s.npmBinary())
	_, miseErr := exec.LookPath(s.miseBinary())
	return AgentRuntimesReport{
		ToolsDir:      s.toolsDir,
		NPMAvailable:  npmErr == nil,
		MiseDir:       s.miseDir,
		MiseAvailable: miseErr == nil,
		Runtimes:      runtimes,
		Toolchains:    toolchains,
		ProviderKeys:  keys,
	}, nil
}

func scrubbedInstallerEnv() []string {
	allowed := []string{"PATH=", "HOME=", "USER=", "TMPDIR=", "LANG=", "LC_", "HTTPS_PROXY=", "HTTP_PROXY=", "NO_PROXY=", "SSL_CERT_", "NODE_EXTRA_CA_CERTS=", "NPM_CONFIG_"}
	out := []string{"CI=1", "NPM_CONFIG_UPDATE_NOTIFIER=false", "NPM_CONFIG_FUND=false", "NPM_CONFIG_AUDIT=false"}
	for _, kv := range os.Environ() {
		for _, p := range allowed {
			if strings.HasPrefix(kv, p) {
				out = append(out, kv)
				break
			}
		}
	}
	return out
}

func runNPM(ctx context.Context, npmBin string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, npmBin, args...)
	cmd.Env = scrubbedInstallerEnv()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process != nil {
			return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		}
		return nil
	}
	cmd.WaitDelay = 3 * time.Second
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (s *Service) acquireRuntimeLock(id string) (func(), error) {
	s.installMu.Lock()
	defer s.installMu.Unlock()
	if s.installing == nil {
		s.installing = make(map[string]bool)
	}
	if s.installing[id] {
		return nil, fmt.Errorf("%w: runtime %q is already being installed or removed", store.ErrConflict, id)
	}
	s.installing[id] = true
	return func() {
		s.installMu.Lock()
		delete(s.installing, id)
		s.installMu.Unlock()
	}, nil
}

// InstallAgentRuntime installs one hardcoded, allowlisted agent CLI into the
// persistent <data-dir>/tools directory (admin-only, outside any DB tx).
func (s *Service) InstallAgentRuntime(ctx context.Context, actor store.User, runtimeID string) (AgentRuntimeStatus, error) {
	if actor.Role != "admin" {
		return AgentRuntimeStatus{}, fmt.Errorf("%w: admin role required", ErrForbidden)
	}
	spec, ok := lookupRuntimeSpec(runtimeID)
	if !ok {
		return AgentRuntimeStatus{}, fmt.Errorf("%w: unknown agent runtime %q", ErrValidation, runtimeID)
	}
	if !spec.Installable || spec.NPMPackage == "" {
		return AgentRuntimeStatus{}, fmt.Errorf("%w: runtime %q cannot be installed automatically via npm", ErrValidation, spec.ID)
	}
	if s.toolsDir == "" {
		return AgentRuntimeStatus{}, fmt.Errorf("%w: managed tools directory is not configured", ErrValidation)
	}
	npmBin := s.npmBinary()
	if _, err := exec.LookPath(npmBin); err != nil {
		return AgentRuntimeStatus{}, fmt.Errorf("%w: npm is not installed in this environment", ErrValidation)
	}

	release, err := s.acquireRuntimeLock(spec.ID)
	if err != nil {
		return AgentRuntimeStatus{}, err
	}
	defer release()

	if err := os.MkdirAll(s.toolsDir, 0o755); err != nil {
		return AgentRuntimeStatus{}, fmt.Errorf("create tools directory: %w", err)
	}

	installCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	out, runErr := runNPM(installCtx, npmBin, "install", "--prefix", s.toolsDir, "--no-audit", "--no-fund", "--", spec.NPMPackage)
	if runErr != nil {
		reason := out
		if len(reason) > 400 {
			reason = reason[len(reason)-400:]
		}
		if reason == "" {
			reason = runErr.Error()
		}
		if auditErr := s.store.RecordAuditEvent(ctx, store.AuditEvent{
			ID:        uuid.NewString(),
			ActorType: "user",
			ActorID:   actor.Username,
			Action:    "agent_runtime_install",
			Result:    "error",
			Reason:    spec.NPMPackage + ": " + reason,
		}); auditErr != nil {
			return AgentRuntimeStatus{}, fmt.Errorf("install %s failed (%s) and audit failed: %w", spec.Name, reason, auditErr)
		}
		return AgentRuntimeStatus{}, fmt.Errorf("%w: install %s failed: %s", ErrGitOperation, spec.Name, reason)
	}

	if auditErr := s.store.RecordAuditEvent(ctx, store.AuditEvent{
		ID:        uuid.NewString(),
		ActorType: "user",
		ActorID:   actor.Username,
		Action:    "agent_runtime_install",
		Result:    "allowed",
		Reason:    fmt.Sprintf("installed %s into %s", spec.NPMPackage, s.toolsDir),
	}); auditErr != nil {
		return AgentRuntimeStatus{}, fmt.Errorf("record runtime install audit: %w", auditErr)
	}

	_, keyMap, err := s.buildProviderKeyStatuses(ctx)
	if err != nil {
		return AgentRuntimeStatus{}, err
	}
	return s.buildRuntimeStatus(spec, keyMap), nil
}

// UninstallAgentRuntime removes a managed CLI from <data-dir>/tools (admin-only).
func (s *Service) UninstallAgentRuntime(ctx context.Context, actor store.User, runtimeID string) (AgentRuntimeStatus, error) {
	if actor.Role != "admin" {
		return AgentRuntimeStatus{}, fmt.Errorf("%w: admin role required", ErrForbidden)
	}
	spec, ok := lookupRuntimeSpec(runtimeID)
	if !ok {
		return AgentRuntimeStatus{}, fmt.Errorf("%w: unknown agent runtime %q", ErrValidation, runtimeID)
	}
	if !spec.Installable || spec.NPMPackage == "" {
		return AgentRuntimeStatus{}, fmt.Errorf("%w: runtime %q is not managed by Cadence", ErrValidation, spec.ID)
	}
	if s.toolsDir == "" {
		return AgentRuntimeStatus{}, fmt.Errorf("%w: managed tools directory is not configured", ErrValidation)
	}
	npmBin := s.npmBinary()
	if _, err := exec.LookPath(npmBin); err != nil {
		return AgentRuntimeStatus{}, fmt.Errorf("%w: npm is not installed in this environment", ErrValidation)
	}

	release, err := s.acquireRuntimeLock(spec.ID)
	if err != nil {
		return AgentRuntimeStatus{}, err
	}
	defer release()

	unCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	out, runErr := runNPM(unCtx, npmBin, "uninstall", "--prefix", s.toolsDir, "--no-audit", "--no-fund", "--", spec.NPMPackage)
	if runErr != nil {
		reason := out
		if reason == "" {
			reason = runErr.Error()
		}
		return AgentRuntimeStatus{}, fmt.Errorf("%w: uninstall %s failed: %s", ErrGitOperation, spec.Name, reason)
	}

	if auditErr := s.store.RecordAuditEvent(ctx, store.AuditEvent{
		ID:        uuid.NewString(),
		ActorType: "user",
		ActorID:   actor.Username,
		Action:    "agent_runtime_uninstall",
		Result:    "allowed",
		Reason:    fmt.Sprintf("uninstalled %s from %s", spec.NPMPackage, s.toolsDir),
	}); auditErr != nil {
		return AgentRuntimeStatus{}, fmt.Errorf("record runtime uninstall audit: %w", auditErr)
	}

	_, keyMap, err := s.buildProviderKeyStatuses(ctx)
	if err != nil {
		return AgentRuntimeStatus{}, err
	}
	return s.buildRuntimeStatus(spec, keyMap), nil
}

func scrubbedMiseEnv(miseDir string) []string {
	allowed := []string{
		"PATH=", "HOME=", "USER=", "TMPDIR=", "LANG=", "LC_",
		"HTTPS_PROXY=", "HTTP_PROXY=", "NO_PROXY=", "SSL_CERT_",
		"GOPATH=", "GOCACHE=", "GOMODCACHE=", "CARGO_HOME=", "RUSTUP_HOME=", "UV_CACHE_DIR=",
	}
	cacheDir := filepath.Join(filepath.Dir(miseDir), "cache", "mise")
	out := []string{
		"CI=1",
		"MISE_YES=1",
		"MISE_DATA_DIR=" + miseDir,
		"MISE_CONFIG_DIR=" + filepath.Join(miseDir, "config"),
		"MISE_STATE_DIR=" + filepath.Join(miseDir, "state"),
		"MISE_CACHE_DIR=" + cacheDir,
	}
	for _, kv := range os.Environ() {
		for _, p := range allowed {
			if strings.HasPrefix(kv, p) {
				out = append(out, kv)
				break
			}
		}
	}
	return out
}

func runMise(ctx context.Context, miseBin, miseDir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, miseBin, args...)
	cmd.Env = scrubbedMiseEnv(miseDir)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process != nil {
			return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		}
		return nil
	}
	cmd.WaitDelay = 3 * time.Second
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// InstallLanguageToolchain installs one hardcoded, allowlisted language/build
// toolchain into persistent <data-dir>/mise storage via mise (admin-only,
// outside any DB transaction).
func (s *Service) InstallLanguageToolchain(ctx context.Context, actor store.User, toolchainID, version string) (LanguageToolchainStatus, error) {
	if actor.Role != "admin" {
		return LanguageToolchainStatus{}, fmt.Errorf("%w: admin role required", ErrForbidden)
	}
	spec, ok := lookupToolchainSpec(toolchainID)
	if !ok {
		return LanguageToolchainStatus{}, fmt.Errorf("%w: unknown language toolchain %q", ErrValidation, toolchainID)
	}
	ver := strings.TrimSpace(version)
	if ver == "" {
		ver = spec.DefaultVersion
	}
	if !validToolchainVersionRe.MatchString(ver) {
		return LanguageToolchainStatus{}, fmt.Errorf("%w: invalid toolchain version %q", ErrValidation, ver)
	}
	if s.miseDir == "" {
		return LanguageToolchainStatus{}, fmt.Errorf("%w: managed mise directory is not configured", ErrValidation)
	}
	miseBin := s.miseBinary()
	if _, err := exec.LookPath(miseBin); err != nil {
		return LanguageToolchainStatus{}, fmt.Errorf("%w: mise is not installed in this environment", ErrValidation)
	}

	release, err := s.acquireRuntimeLock("toolchain:" + spec.ID)
	if err != nil {
		return LanguageToolchainStatus{}, err
	}
	defer release()

	for _, dir := range []string{
		s.miseDir,
		filepath.Join(s.miseDir, "config"),
		filepath.Join(s.miseDir, "state"),
		filepath.Join(filepath.Dir(s.miseDir), "cache", "mise"),
	} {
		if mkErr := os.MkdirAll(dir, 0o755); mkErr != nil {
			return LanguageToolchainStatus{}, fmt.Errorf("create mise directory: %w", mkErr)
		}
	}

	target := spec.MiseTool + "@" + ver
	installCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()

	out, runErr := runMise(installCtx, miseBin, s.miseDir, "use", "--global", "--", target)
	if runErr != nil {
		reason := out
		if len(reason) > 400 {
			reason = reason[len(reason)-400:]
		}
		if reason == "" {
			reason = runErr.Error()
		}
		if auditErr := s.store.RecordAuditEvent(ctx, store.AuditEvent{
			ID:        uuid.NewString(),
			ActorType: "user",
			ActorID:   actor.Username,
			Action:    "toolchain_install",
			Result:    "error",
			Reason:    target + ": " + reason,
		}); auditErr != nil {
			return LanguageToolchainStatus{}, fmt.Errorf("install %s failed (%s) and audit failed: %w", spec.Name, reason, auditErr)
		}
		return LanguageToolchainStatus{}, fmt.Errorf("%w: install %s failed: %s", ErrGitOperation, spec.Name, reason)
	}

	// Ensure shims are materialized immediately in <miseDir>/shims.
	_, _ = runMise(installCtx, miseBin, s.miseDir, "reshim", "--force")

	if auditErr := s.store.RecordAuditEvent(ctx, store.AuditEvent{
		ID:        uuid.NewString(),
		ActorType: "user",
		ActorID:   actor.Username,
		Action:    "toolchain_install",
		Result:    "allowed",
		Reason:    fmt.Sprintf("installed %s into %s", target, s.miseDir),
	}); auditErr != nil {
		return LanguageToolchainStatus{}, fmt.Errorf("record toolchain install audit: %w", auditErr)
	}

	return s.buildToolchainStatus(spec), nil
}

// UninstallLanguageToolchain removes a mise-managed language toolchain from
// <data-dir>/mise (admin-only, outside any DB transaction).
func (s *Service) UninstallLanguageToolchain(ctx context.Context, actor store.User, toolchainID string) (LanguageToolchainStatus, error) {
	if actor.Role != "admin" {
		return LanguageToolchainStatus{}, fmt.Errorf("%w: admin role required", ErrForbidden)
	}
	spec, ok := lookupToolchainSpec(toolchainID)
	if !ok {
		return LanguageToolchainStatus{}, fmt.Errorf("%w: unknown language toolchain %q", ErrValidation, toolchainID)
	}
	if s.miseDir == "" {
		return LanguageToolchainStatus{}, fmt.Errorf("%w: managed mise directory is not configured", ErrValidation)
	}
	miseBin := s.miseBinary()
	if _, err := exec.LookPath(miseBin); err != nil {
		return LanguageToolchainStatus{}, fmt.Errorf("%w: mise is not installed in this environment", ErrValidation)
	}

	release, err := s.acquireRuntimeLock("toolchain:" + spec.ID)
	if err != nil {
		return LanguageToolchainStatus{}, err
	}
	defer release()

	unCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	// Remove from global config and prune installed versions; fall back to
	// uninstall --all if the tool was installed outside global config.
	out, unuseErr := runMise(unCtx, miseBin, s.miseDir, "unuse", "--global", "--", spec.MiseTool)
	if unuseErr != nil {
		if out2, unErr2 := runMise(unCtx, miseBin, s.miseDir, "uninstall", "--all", "--", spec.MiseTool); unErr2 != nil {
			reason := out2
			if reason == "" {
				reason = out
			}
			if reason == "" {
				reason = unErr2.Error()
			}
			return LanguageToolchainStatus{}, fmt.Errorf("%w: uninstall %s failed: %s", ErrGitOperation, spec.Name, reason)
		}
	}
	_, _ = runMise(unCtx, miseBin, s.miseDir, "reshim", "--force")

	if auditErr := s.store.RecordAuditEvent(ctx, store.AuditEvent{
		ID:        uuid.NewString(),
		ActorType: "user",
		ActorID:   actor.Username,
		Action:    "toolchain_uninstall",
		Result:    "allowed",
		Reason:    fmt.Sprintf("uninstalled %s from %s", spec.MiseTool, s.miseDir),
	}); auditErr != nil {
		return LanguageToolchainStatus{}, fmt.Errorf("record toolchain uninstall audit: %w", auditErr)
	}

	return s.buildToolchainStatus(spec), nil
}

// SetProviderKey encrypts and stores an allowlisted LLM API key in SQLite
// (admin-only, write-only — plaintext is never returned or logged).
func (s *Service) SetProviderKey(ctx context.Context, actor store.User, envVar, rawKey string) (ProviderKeyStatus, error) {
	if actor.Role != "admin" {
		return ProviderKeyStatus{}, fmt.Errorf("%w: admin role required", ErrForbidden)
	}
	spec, ok := lookupProviderKeySpec(envVar)
	if !ok {
		return ProviderKeyStatus{}, fmt.Errorf("%w: unsupported provider key %q", ErrValidation, envVar)
	}
	trimmed := strings.TrimSpace(rawKey)
	if trimmed == "" {
		return ProviderKeyStatus{}, fmt.Errorf("%w: API key value is required", ErrValidation)
	}
	if len(s.encKey) != 32 {
		return ProviderKeyStatus{}, fmt.Errorf("%w: credential encryption key not configured", ErrValidation)
	}
	enc, err := secret.Encrypt(trimmed, s.encKey)
	if err != nil {
		return ProviderKeyStatus{}, fmt.Errorf("encrypt provider key: %w", err)
	}
	saved, err := s.store.UpsertProviderCredential(ctx, store.ProviderCredential{
		EnvVar:              spec.EnvVar,
		CredentialEncrypted: enc,
		UpdatedByUserID:     actor.ID,
	})
	if err != nil {
		return ProviderKeyStatus{}, err
	}
	if auditErr := s.store.RecordAuditEvent(ctx, store.AuditEvent{
		ID:        uuid.NewString(),
		ActorType: "user",
		ActorID:   actor.Username,
		Action:    "provider_key_set",
		Result:    "allowed",
		Reason:    "stored encrypted credential for " + spec.EnvVar,
	}); auditErr != nil {
		return ProviderKeyStatus{}, fmt.Errorf("record provider key audit: %w", auditErr)
	}

	source := "vault"
	if strings.TrimSpace(os.Getenv(spec.EnvVar)) != "" {
		source = "env"
	}
	return ProviderKeyStatus{
		EnvVar:     spec.EnvVar,
		Label:      spec.Label,
		Hint:       spec.Hint,
		Source:     source,
		Configured: true,
		UpdatedAt:  saved.UpdatedAt,
	}, nil
}

// DeleteProviderKey removes an encrypted provider key from Cadence's vault (admin-only).
func (s *Service) DeleteProviderKey(ctx context.Context, actor store.User, envVar string) error {
	if actor.Role != "admin" {
		return fmt.Errorf("%w: admin role required", ErrForbidden)
	}
	spec, ok := lookupProviderKeySpec(envVar)
	if !ok {
		return fmt.Errorf("%w: unsupported provider key %q", ErrValidation, envVar)
	}
	if err := s.store.DeleteProviderCredential(ctx, spec.EnvVar); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return store.ErrNotFound
		}
		return err
	}
	if auditErr := s.store.RecordAuditEvent(ctx, store.AuditEvent{
		ID:        uuid.NewString(),
		ActorType: "user",
		ActorID:   actor.Username,
		Action:    "provider_key_delete",
		Result:    "allowed",
		Reason:    "removed stored credential for " + spec.EnvVar,
	}); auditErr != nil {
		return fmt.Errorf("record provider key delete audit: %w", auditErr)
	}
	return nil
}
