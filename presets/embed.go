package presets

import (
	_ "embed"
	"encoding/json"
)

//go:embed agents.json
var agentsJSON []byte

// AgentPreset defines a built-in starter agent profile users can hire in one click.
type AgentPreset struct {
	Slug         string `json:"slug"`
	Name         string `json:"name"`
	Handle       string `json:"handle"`
	Provider     string `json:"provider"`
	Model        string `json:"model"`
	CLICommand   string `json:"cli_command"`
	Role         string `json:"role"`
	Discipline   string `json:"discipline"`
	EffortTier   string `json:"effort_tier"`
	AvatarColor  string `json:"avatar_color"`
	Description  string `json:"description"`
	SystemPrompt string `json:"system_prompt"`
}

// DefaultAgents returns the embedded starter agent presets.
func DefaultAgents() ([]AgentPreset, error) {
	var out []AgentPreset
	if err := json.Unmarshal(agentsJSON, &out); err != nil {
		return nil, err
	}
	return out, nil
}
