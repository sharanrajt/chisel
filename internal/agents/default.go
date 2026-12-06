package agents

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"chisel/internal/core"
	"chisel/internal/utils"
)

type AgentConfig struct {
	SystemTemplate             string  `json:"system_template" yaml:"system_template"`
	InstanceTemplate           string  `json:"instance_template" yaml:"instance_template"`
	StepLimit                  int     `json:"step_limit" yaml:"step_limit"`
	CostLimit                  float64 `json:"cost_limit" yaml:"cost_limit"`
	WallTimeLimitSeconds       int     `json:"wall_time_limit_seconds" yaml:"wall_time_limit_seconds"`
	MaxConsecutiveFormatErrors int     `json:"max_consecutive_format_errors" yaml:"max_consecutive_format_errors"`
	OutputPath                 string  `json:"output_path" yaml:"output_path"`
}

func DefaultAgentConfig() AgentConfig {
	return AgentConfig{
		CostLimit:                  3.0,
		MaxConsecutiveFormatErrors: 3,
	}
}

// DefaultAgent implements the core autonomous LM -> bash -> observation loop.
type DefaultAgent struct {
	Config                   AgentConfig
	AgentType                string
	Messages                 []core.Message
	Model                    core.Model
	Env                      core.Environment
	ExtraTemplateVars        map[string]any
	Cost                     float64
	NCalls                   int
	NConsecutiveFormatErrors int
	StartTime                time.Time
	OnAddMessages            func(msgs []core.Message)
	OnStep                   func(a *DefaultAgent)
	OnSerialize              func(data map[string]any) map[string]any
}

func NewDefaultAgent(model core.Model, env core.Environment, cfg AgentConfig) *DefaultAgent {
	return &DefaultAgent{
		Config:            cfg,
		AgentType:         "agents.DefaultAgent",
		Model:             model,
		Env:               env,
		ExtraTemplateVars: make(map[string]any),
		StartTime:         time.Now(),
	}
}

func (a *DefaultAgent) GetTemplateVars(extra map[string]any) map[string]any {
	elapsed := int(time.Since(a.StartTime).Seconds())
	return utils.RecursiveMerge(
		map[string]any{
			"system_template":               a.Config.SystemTemplate,
			"instance_template":             a.Config.InstanceTemplate,
			"step_limit":                    a.Config.StepLimit,
			"cost_limit":                    a.Config.CostLimit,
			"wall_time_limit_seconds":       a.Config.WallTimeLimitSeconds,
			"max_consecutive_format_errors": a.Config.MaxConsecutiveFormatErrors,
			"output_path":                   a.Config.OutputPath,
		},
		a.Env.GetTemplateVars(),
		a.Model.GetTemplateVars(),
		map[string]any{
			"n_model_calls":   a.NCalls,
			"model_cost":      a.Cost,
			"elapsed_seconds": elapsed,
		},
		a.ExtraTemplateVars,
		extra,
	)
}

func (a *DefaultAgent) renderTemplate(tmpl string) (string, error) {
	return utils.RenderTemplate(tmpl, a.GetTemplateVars(nil))
}

func (a *DefaultAgent) AddMessages(msgs ...core.Message) []core.Message {
	if a.OnAddMessages != nil && len(msgs) > 0 {
		a.OnAddMessages(msgs)
	}
	a.Messages = append(a.Messages, msgs...)
	return msgs
}

func (a *DefaultAgent) HandleUncaughtException(err error) []core.Message {
	return a.AddMessages(a.Model.FormatMessage("exit", err.Error(), map[string]any{
		"exit_status":   fmt.Sprintf("%T", err),
		"submission":    "",
		"exception_str": err.Error(),
	}))
}

func (a *DefaultAgent) InitRun(task string, extraVars map[string]any) error {
	a.StartTime = time.Now()
	a.Messages = nil
	a.Cost = 0
	a.NCalls = 0
	a.NConsecutiveFormatErrors = 0
	a.ExtraTemplateVars = utils.RecursiveMerge(a.ExtraTemplateVars, map[string]any{"task": task}, extraVars)

	sysContent, err := a.renderTemplate(a.Config.SystemTemplate)
	if err != nil {
		return fmt.Errorf("render system_template: %w", err)
	}
	instContent, err := a.renderTemplate(a.Config.InstanceTemplate)
	if err != nil {
		return fmt.Errorf("render instance_template: %w", err)
	}

	a.AddMessages(
		a.Model.FormatMessage("system", sysContent, nil),
		a.Model.FormatMessage("user", instContent, nil),
	)
	return nil
}

func (a *DefaultAgent) Run(task string, extraVars map[string]any) (map[string]any, error) {
	if err := a.InitRun(task, extraVars); err != nil {
		return nil, err
	}
	return a.RunLoop(a.Step)
}

// RunLoop executes stepFn until an exit message is added or an uncaught error occurs.
func (a *DefaultAgent) RunLoop(stepFn func() error) (map[string]any, error) {
	for {
		err := stepFn()
		if err == nil {
			a.NConsecutiveFormatErrors = 0
		} else {
			var fmtErr *core.FormatError
			var flowErr core.FlowInterrupter
			switch {
			case errors.As(err, &fmtErr):
				// The model call was billed before parsing failed, so Query() could not add its cost.
				if len(fmtErr.Messages) > 0 && fmtErr.Messages[0].Extra != nil {
					if c, ok := fmtErr.Messages[0].Extra["cost"].(float64); ok {
						a.Cost += c
					}
				}
				a.NConsecutiveFormatErrors++
				if a.Config.MaxConsecutiveFormatErrors > 0 && a.NConsecutiveFormatErrors >= a.Config.MaxConsecutiveFormatErrors {
					msgs := append(append([]core.Message{}, fmtErr.Messages...), core.Message{
						Role:    "exit",
						Content: "RepeatedFormatError",
						Extra:   map[string]any{"exit_status": "RepeatedFormatError", "submission": ""},
					})
					a.AddMessages(msgs...)
				} else {
					a.AddMessages(fmtErr.Messages...)
				}
			case errors.As(err, &flowErr):
				a.AddMessages(flowErr.FlowMessages()...)
			default:
				a.HandleUncaughtException(err)
				_, _ = a.Save(a.Config.OutputPath)
				return nil, err
			}
		}

		if _, saveErr := a.Save(a.Config.OutputPath); saveErr != nil {
			return nil, saveErr
		}
		if len(a.Messages) > 0 && a.Messages[len(a.Messages)-1].Role == "exit" {
			break
		}
	}

	if len(a.Messages) == 0 {
		return map[string]any{}, nil
	}
	lastExtra := a.Messages[len(a.Messages)-1].Extra
	if lastExtra == nil {
		return map[string]any{}, nil
	}
	return lastExtra, nil
}

func (a *DefaultAgent) Step() error {
	if a.OnStep != nil {
		a.OnStep(a)
	}
	msg, err := a.Query()
	if err != nil {
		return err
	}
	_, err = a.ExecuteActions(msg)
	return err
}

func (a *DefaultAgent) Query() (core.Message, error) {
	if (a.Config.StepLimit > 0 && a.NCalls >= a.Config.StepLimit) ||
		(a.Config.CostLimit > 0 && a.Cost >= a.Config.CostLimit) {
		return core.Message{}, core.NewLimitsExceededError(core.Message{
			Role:    "exit",
			Content: "LimitsExceeded",
			Extra:   map[string]any{"exit_status": "LimitsExceeded", "submission": ""},
		})
	}
	if a.Config.WallTimeLimitSeconds > 0 && int(time.Since(a.StartTime).Seconds()) >= a.Config.WallTimeLimitSeconds {
		return core.Message{}, core.NewTimeExceededError(core.Message{
			Role:    "exit",
			Content: "TimeExceeded",
			Extra:   map[string]any{"exit_status": "TimeExceeded", "submission": ""},
		})
	}

	a.NCalls++
	msg, err := a.Model.Query(a.Messages)
	if err != nil {
		return core.Message{}, err
	}
	if msg.Extra != nil {
		if c, ok := msg.Extra["cost"].(float64); ok {
			a.Cost += c
		}
	}
	a.AddMessages(msg)
	return msg, nil
}

func (a *DefaultAgent) ExecuteActions(msg core.Message) ([]core.Message, error) {
	actions := extractActions(msg)
	outputs := make([]core.ExecOutput, 0, len(actions))
	for _, action := range actions {
		out, err := a.Env.Execute(action, "")
		if err != nil {
			return nil, err
		}
		outputs = append(outputs, out)
	}
	obsMsgs, err := a.Model.FormatObservationMessages(msg, outputs, a.GetTemplateVars(nil))
	if err != nil {
		return nil, err
	}
	return a.AddMessages(obsMsgs...), nil
}

func extractActions(msg core.Message) []core.Action {
	if msg.Extra == nil {
		return nil
	}
	if actions, ok := msg.Extra["actions"].([]core.Action); ok {
		return actions
	}
	return nil
}

func (a *DefaultAgent) Serialize(extraDicts ...map[string]any) map[string]any {
	var exitStatus, submission any = "", ""
	if len(a.Messages) > 0 {
		lastExtra := a.Messages[len(a.Messages)-1].Extra
		if lastExtra != nil {
			if v, ok := lastExtra["exit_status"]; ok {
				exitStatus = v
			}
			if v, ok := lastExtra["submission"]; ok {
				submission = v
			}
		}
	}

	agentType := a.AgentType
	if agentType == "" {
		agentType = "agents.DefaultAgent"
	}
	agentData := map[string]any{
		"info": map[string]any{
			"model_stats": map[string]any{
				"instance_cost": a.Cost,
				"api_calls":     a.NCalls,
			},
			"config": map[string]any{
				"agent":      a.Config,
				"agent_type": agentType,
			},
			"chisel_version": core.Version,
			"exit_status":    exitStatus,
			"submission":     submission,
		},
		"messages":          a.Messages,
		"trajectory_format": "chisel-1.1",
	}

	dicts := []map[string]any{agentData, a.Model.Serialize(), a.Env.Serialize()}
	dicts = append(dicts, extraDicts...)
	merged := utils.RecursiveMerge(dicts...)
	if a.OnSerialize != nil {
		merged = a.OnSerialize(merged)
	}
	return merged
}

func (a *DefaultAgent) Save(path string, extraDicts ...map[string]any) (map[string]any, error) {
	data := a.Serialize(extraDicts...)
	if path != "" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, err
		}
		raw, err := json.MarshalIndent(data, "", "  ")
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			return nil, err
		}
	}
	return data, nil
}
