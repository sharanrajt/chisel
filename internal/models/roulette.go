package models

import (
	"fmt"
	"math/rand"

	"chisel/internal/core"
)

type RouletteModelConfig struct {
	ModelName   string           `json:"model_name" yaml:"model_name"`
	ModelKwargs []map[string]any `json:"model_kwargs" yaml:"model_kwargs"`
	Sequence    []int            `json:"sequence,omitempty" yaml:"sequence,omitempty"`
}

// RouletteModel selects one of several sub-models at each Query() call.
// When interleaving is true, selection is deterministic (cyclic or via Sequence).
type RouletteModel struct {
	Config       RouletteModelConfig
	Models       []core.Model
	interleaving bool
	nCalls       int
}

func NewRouletteModel(cfg RouletteModelConfig, interleaving bool) (*RouletteModel, error) {
	if len(cfg.ModelKwargs) == 0 {
		return nil, fmt.Errorf("roulette/interleaving model requires at least one entry in model_kwargs")
	}
	if cfg.ModelName == "" {
		if interleaving {
			cfg.ModelName = "interleaving"
		} else {
			cfg.ModelName = "roulette"
		}
	}
	subModels := make([]core.Model, 0, len(cfg.ModelKwargs))
	for i, mc := range cfg.ModelKwargs {
		m, err := NewModel("", mc)
		if err != nil {
			return nil, fmt.Errorf("init sub-model %d: %w", i, err)
		}
		subModels = append(subModels, m)
	}
	return &RouletteModel{
		Config:       cfg,
		Models:       subModels,
		interleaving: interleaving,
	}, nil
}

func (m *RouletteModel) selectModel() core.Model {
	if !m.interleaving {
		return m.Models[rand.Intn(len(m.Models))]
	}
	if len(m.Config.Sequence) == 0 {
		return m.Models[m.nCalls%len(m.Models)]
	}
	idx := m.Config.Sequence[m.nCalls%len(m.Config.Sequence)]
	return m.Models[idx%len(m.Models)]
}

func (m *RouletteModel) Query(messages []core.Message) (core.Message, error) {
	selected := m.selectModel()
	m.nCalls++
	msg, err := selected.Query(messages)
	if err != nil {
		return core.Message{}, err
	}
	if msg.Extra == nil {
		msg.Extra = make(map[string]any)
	}
	if tv := selected.GetTemplateVars(); tv != nil {
		msg.Extra["model_name"] = tv["model_name"]
	}
	return msg, nil
}

func (m *RouletteModel) FormatMessage(role, content string, extra map[string]any) core.Message {
	return m.Models[0].FormatMessage(role, content, extra)
}

func (m *RouletteModel) FormatObservationMessages(
	message core.Message,
	outputs []core.ExecOutput,
	templateVars map[string]any,
) ([]core.Message, error) {
	return m.Models[0].FormatObservationMessages(message, outputs, templateVars)
}

func (m *RouletteModel) GetTemplateVars() map[string]any {
	return map[string]any{
		"model_name": m.Config.ModelName,
	}
}

func (m *RouletteModel) Serialize() map[string]any {
	modelType := "models.RouletteModel"
	if m.interleaving {
		modelType = "models.InterleavingModel"
	}
	return map[string]any{
		"info": map[string]any{
			"config": map[string]any{
				"model":      m.Config,
				"model_type": modelType,
			},
		},
	}
}
