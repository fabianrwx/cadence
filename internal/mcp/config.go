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
// JSON keys, and adds .mcp.json to .git/info/exclude.
func ReconcileProjectMCPConfig(ctx context.Context, rootDir, baseURL, token string) error {
	if strings.TrimSpace(rootDir) == "" || strings.TrimSpace(baseURL) == "" {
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
