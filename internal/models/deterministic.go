package models

import (
	"encoding/json"
	"fmt"
	"time"

	"chisel/internal/core"
)

type DeterministicConfig struct {
	ModelName           string   `json:"model_name" yaml:"model_name"`
	Outputs             []string `json:"outputs" yaml:"outputs"`
	ObservationTemplate string   `json:"observation_template" yaml:"observation_template"`
	FormatErrorTemplate string   `json:"format_error_template" yaml:"format_error_template"`
	CostPerCall         float64  `json:"cost_per_call" yaml:"cost_per_call"`
}

// DeterministicModel replays scripted commands for testing (mirrors test_models.DeterministicModel).
type DeterministicModel struct {
	Config DeterministicConfig
	idx    int
}

func NewDeterministicModel(cfg DeterministicConfig) *DeterministicModel {
	if cfg.ModelName == "" {
		cfg.ModelName = "deterministic"
	}
	if cfg.ObservationTemplate == "" {
		cfg.ObservationTemplate = defaultObservationTemplate
	}
	if cfg.FormatErrorTemplate == "" {
		cfg.FormatErrorTemplate = defaultFormatErrorTemplate
	}
	if cfg.CostPerCall == 0 {
		cfg.CostPerCall = 1.0
	}
	return &DeterministicModel{Config: cfg}
}

func (m *DeterministicModel) Query(_ []core.Message) (core.Message, error) {
	if m.idx >= len(m.Config.Outputs) {
		return core.Message{}, fmt.Errorf("deterministic model exhausted %d scripted outputs", len(m.Config.Outputs))
	}
	command := m.Config.Outputs[m.idx]
	m.idx++

	if err := GlobalStats.Add(m.Config.CostPerCall); err != nil {
		return core.Message{}, err
	}

	argsJSON, _ := json.Marshal(map[string]string{"command": command})
	tc := core.ToolCall{
		ID:   fmt.Sprintf("call_%d", m.idx),
		Type: "function",
		Function: core.ToolFunction{
			Name:      "bash",
			Arguments: string(argsJSON),
		},
	}

	actions, err := ParseToolCallActions([]core.ToolCall{tc}, "tool_calls", m.Config.FormatErrorTemplate)
	if err != nil {
		return core.Message{}, err
	}

	return core.Message{
		Role:      "assistant",
		Content:   "",
		ToolCalls: []core.ToolCall{tc},
		Extra: map[string]any{
			"actions":   actions,
			"cost":      m.Config.CostPerCall,
			"timestamp": float64(time.Now().UnixNano()) / 1e9,
		},
	}, nil
}

func (m *DeterministicModel) FormatMessage(role, content string, extra map[string]any) core.Message {
	return core.Message{Role: role, Content: content, Extra: extra}
}

func (m *DeterministicModel) FormatObservationMessages(
	message core.Message,
	outputs []core.ExecOutput,
	templateVars map[string]any,
) ([]core.Message, error) {
	var actions []core.Action
	if message.Extra != nil {
		if rawActions, ok := message.Extra["actions"].([]core.Action); ok {
			actions = rawActions
		}
	}
	return FormatToolCallObservationMessages(actions, outputs, m.Config.ObservationTemplate, templateVars)
}

func (m *DeterministicModel) GetTemplateVars() map[string]any {
	return map[string]any{"model_name": m.Config.ModelName}
}

func (m *DeterministicModel) Serialize() map[string]any {
	return map[string]any{
		"info": map[string]any{
			"config": map[string]any{
				"model":      m.Config,
				"model_type": "models.DeterministicModel",
			},
		},
	}
}
