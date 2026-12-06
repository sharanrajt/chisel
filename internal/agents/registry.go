package agents

import (
	"encoding/json"
	"fmt"

	"chisel/internal/core"
	"chisel/internal/utils"
)

// NewAgent constructs an Agent from a config map.
func NewAgent(model core.Model, env core.Environment, cfg map[string]any, defaultType string) (core.Agent, error) {
	c := utils.DeepCopyMap(cfg)
	agentClass := defaultType
	if raw, ok := c["agent_class"].(string); ok && raw != "" {
		agentClass = raw
	}
	delete(c, "agent_class")

	rawJSON, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}

	switch agentClass {
	case "", "default":
		agentCfg := DefaultAgentConfig()
		if err := json.Unmarshal(rawJSON, &agentCfg); err != nil {
			return nil, fmt.Errorf("invalid default agent config: %w", err)
		}
		return NewDefaultAgent(model, env, agentCfg), nil
	case "interactive":
		iaCfg := DefaultInteractiveAgentConfig()
		if err := json.Unmarshal(rawJSON, &iaCfg); err != nil {
			return nil, fmt.Errorf("invalid interactive agent config: %w", err)
		}
		return NewInteractiveAgent(model, env, iaCfg)
	default:
		return nil, fmt.Errorf("unknown agent type: %q (available: default, interactive)", agentClass)
	}
}
