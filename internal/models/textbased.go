package models

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"chisel/internal/core"
	"chisel/internal/utils"
)

const (
	DefaultActionRegex              = `(?s)` + "```" + `chisel_bash_command\s*\n(.*?)\n` + "```"
	defaultTextbasedFormatErrorTmpl = "Please always provide EXACTLY ONE action in triple backticks, found {{len .actions}} actions."
)

// ParseRegexActions extracts commands from text output using actionRegex.
// Returns *core.FormatError if the number of matched actions != 1.
func ParseRegexActions(content, actionRegex, formatErrorTemplate, finishReason string) ([]core.Action, error) {
	if actionRegex == "" {
		actionRegex = DefaultActionRegex
	}
	if !strings.HasPrefix(actionRegex, "(?") {
		actionRegex = "(?s)" + actionRegex
	}
	re, err := regexp.Compile(actionRegex)
	if err != nil {
		return nil, fmt.Errorf("invalid action_regex %q: %w", actionRegex, err)
	}

	matches := re.FindAllStringSubmatch(content, -1)
	extracted := make([]string, 0, len(matches))
	for _, m := range matches {
		if len(m) > 1 {
			extracted = append(extracted, strings.TrimSpace(m[1]))
		} else if len(m) == 1 {
			extracted = append(extracted, strings.TrimSpace(m[0]))
		}
	}

	if len(extracted) != 1 {
		errMsg := fmt.Sprintf("Expected exactly 1 action, found %d.", len(extracted))
		tmpl := formatErrorTemplate
		if tmpl == "" {
			tmpl = defaultTextbasedFormatErrorTmpl
		}
		rendered, renderErr := utils.RenderTemplate(tmpl, map[string]any{
			"actions":        extracted,
			"error":          errMsg,
			"finish_reason":  finishReason,
			"has_tool_calls": false,
		})
		if renderErr != nil {
			rendered = errMsg
		}
		return nil, core.NewFormatError(core.Message{
			Role:    "user",
			Content: rendered,
			Extra: map[string]any{
				"interrupt_type": "FormatError",
				"n_actions":      len(extracted),
				"model_response": content,
			},
		})
	}

	return []core.Action{{Command: extracted[0]}}, nil
}

// FormatTextObservationMessages formats execution outputs into user observation messages.
func FormatTextObservationMessages(
	outputs []core.ExecOutput,
	observationTemplate string,
	templateVars map[string]any,
	multimodalRegex string,
) ([]core.Message, error) {
	results := make([]core.Message, 0, len(outputs))
	for _, out := range outputs {
		vars := utils.RecursiveMerge(templateVars, map[string]any{
			"output": map[string]any{
				"output":         out.Output,
				"returncode":     out.ReturnCode,
				"exception_info": out.ExceptionInfo,
			},
		})
		content, err := utils.RenderTemplate(observationTemplate, vars)
		if err != nil {
			return nil, fmt.Errorf("render observation template: %w", err)
		}

		extra := map[string]any{
			"raw_output":     out.Output,
			"returncode":     out.ReturnCode,
			"timestamp":      float64(time.Now().UnixNano()) / 1e9,
			"exception_info": out.ExceptionInfo,
		}
		for k, v := range out.Extra {
			extra[k] = v
		}
		if blocks, err := ExpandContentString(content, multimodalRegex); err == nil && len(blocks) > 0 {
			extra["content_parts"] = blocks
		}
		results = append(results, core.Message{
			Role:    "user",
			Content: content,
			Extra:   extra,
		})
	}
	return results, nil
}

// TextbasedModel runs chat completions without tool schemas and parses bash blocks via regex.
type TextbasedModel struct {
	*OpenAICompatModel
	ActionRegex string
}

func NewTextbasedModel(cfg OpenAICompatConfig, actionRegex string, openrouter bool) *TextbasedModel {
	if cfg.FormatErrorTemplate == "" {
		cfg.FormatErrorTemplate = defaultTextbasedFormatErrorTmpl
	}
	if actionRegex == "" {
		actionRegex = DefaultActionRegex
	}

	var base *OpenAICompatModel
	if openrouter {
		base = NewOpenRouterModel(cfg).OpenAICompatModel
		base.behavior.modelType = "models.OpenRouterTextbasedModel"
	} else {
		base = NewOpenAICompatModel(cfg)
		base.behavior.modelType = "models.LitellmTextbasedModel"
	}
	base.behavior.disableTools = true
	tm := &TextbasedModel{
		OpenAICompatModel: base,
		ActionRegex:       actionRegex,
	}
	base.behavior.parseActions = func(choice chatChoice, rawResp []byte) ([]core.Action, error) {
		return ParseRegexActions(choice.Message.Content, tm.ActionRegex, tm.Config.FormatErrorTemplate, choice.FinishReason)
	}
	return tm
}

func (m *TextbasedModel) FormatObservationMessages(
	_ core.Message,
	outputs []core.ExecOutput,
	templateVars map[string]any,
) ([]core.Message, error) {
	return FormatTextObservationMessages(outputs, m.Config.ObservationTemplate, templateVars, m.Config.MultimodalRegex)
}
