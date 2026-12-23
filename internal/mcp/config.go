package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/fabianrwx/cadence/internal/vcs"
)

// CadenceCommand resolves a durable executable path for .mcp.json stdio entries,
// avoiding ephemeral `go run` temp binaries.
func CadenceCommand() string {
	if override := strings.TrimSpace(os.Getenv("CADENCE_MCP_COMMAND")); override != "" {
		return override
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		if !strings.Contains(exe, "go-build") && !strings.HasPrefix(exe, os.TempDir()) {
			return exe
		}
	}
	if found, err := exec.LookPath("cadence"); err == nil && found != "" {
		return found
	}
	return "cadence"
}

// ReconcileProjectMCPConfig atomically updates the "cadence" entry in
// <rootDir>/.mcp.json while preserving all foreign MCP servers and top-level
// JSON keys, and adds .mcp.json to .git/info/exclude. If <rootDir>/.mcp.json
// is already tracked by Git (e.g. a cloned repo with a committed legacy config),
// it is left untouched so `git status` stays clean (headless runs always load
// Cadence's isolated MCP config outside the repo).
func ReconcileProjectMCPConfig(ctx context.Context, rootDir, baseURL, token string) error {
	if strings.TrimSpace(rootDir) == "" || strings.TrimSpace(baseURL) == "" {
		return nil
	}
	if _, err := vcs.RunGit(ctx, rootDir, "ls-files", "--error-unmatch", ".mcp.json"); err == nil {
		// Tracked in Git: do not dirty the user's working tree.
		return nil
	}
	cfgPath := filepath.Join(rootDir, ".mcp.json")
	doc := map[string]any{}
	if existing, err := os.ReadFile(cfgPath); err == nil {
		_ = json.Unmarshal(existing, &doc)
	}
	servers, ok := doc["mcpServers"].(map[string]any)
	if !ok || servers == nil {
		servers = map[string]any{}
	}

	endpoint := strings.TrimRight(baseURL, "/") + "/mcp"
	servers["cadence"] = map[string]any{
		"command": CadenceCommand(),
		"args":    []string{"mcp", "--url", endpoint, "--token", token},
	}
	doc["mcpServers"] = servers

	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')

	tmp, err := os.CreateTemp(rootDir, ".mcp.json.*")
	if err != nil {
		return fmt.Errorf("mcp: temp config: %w", err)
	}
	tmpPath := tmp.Name()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, cfgPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}

	_ = vcs.EnsureLocalExclude(ctx, rootDir, ".mcp.json")
	return nil
}

// HasCadenceServer reports whether a .mcp.json payload already defines a
// "cadence" MCP server entry with non-empty --url and --token arguments.
func HasCadenceServer(raw []byte) bool {
	var doc struct {
		MCPServers map[string]struct {
			Args []string `json:"args"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return false
	}
	srv, ok := doc.MCPServers["cadence"]
	if !ok {
		return false
	}
	var hasURL, hasToken bool
	for i := 0; i < len(srv.Args)-1; i++ {
		if srv.Args[i] == "--url" && strings.TrimSpace(srv.Args[i+1]) != "" {
			hasURL = true
		}
		if srv.Args[i] == "--token" && strings.TrimSpace(srv.Args[i+1]) != "" {
			hasToken = true
		}
	}
	return hasURL && hasToken
}

// IsolatedMCPConfigPath returns the deterministic path for a project's
// Cadence-only MCP config stored outside the git repository.
func IsolatedMCPConfigPath(dir, projectKey string) string {
	if strings.TrimSpace(dir) == "" {
		return ""
	}
	safeKey := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, projectKey)
	if safeKey == "" {
		safeKey = "project"
	}
	return filepath.Join(dir, safeKey+".mcp.json")
}

// WriteIsolatedCadenceMCPConfig writes a Cadence-only MCP config JSON file
// outside the repository (mode 0600, atomic rename) so headless agent runs
// using --strict-mcp-config never accidentally invoke legacy/foreign MCP
// servers (such as Shepherd or other trackers) committed in a cloned repo.
func WriteIsolatedCadenceMCPConfig(dir, projectKey, endpoint, token string) (string, error) {
	if strings.TrimSpace(dir) == "" || strings.TrimSpace(endpoint) == "" || strings.TrimSpace(token) == "" {
		return "", nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	cfgPath := IsolatedMCPConfigPath(dir, projectKey)
	doc := map[string]any{
		"mcpServers": map[string]any{
			"cadence": map[string]any{
				"command": CadenceCommand(),
				"args":    []string{"mcp", "--url", endpoint, "--token", token},
			},
		},
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return "", err
	}
	raw = append(raw, '\n')

	tmp, err := os.CreateTemp(dir, ".cadence-mcp.*")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return "", err
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := os.Rename(tmpPath, cfgPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return cfgPath, nil
}
