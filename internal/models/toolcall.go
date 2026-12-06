package models

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"chisel/internal/core"
	"chisel/internal/utils"
)

// BashToolDefinition returns the OpenAI tool schema for the bash tool.
func BashToolDefinition() map[string]any {
	return map[string]any{
		"type": "function",
		"function": map[string]any{
			"name":        "bash",
			"description": "Execute a bash command",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"command": map[string]any{
						"type":        "string",
						"description": "The bash command to execute",
					},
				},
				"required": []string{"command"},
			},
		},
	}
}

// ParseToolCallActions extracts bash actions from tool calls or returns *core.FormatError.
func ParseToolCallActions(toolCalls []core.ToolCall, finishReason, formatErrorTemplate string) ([]core.Action, error) {
	if len(toolCalls) == 0 {
		msg, err := renderFormatError(
			formatErrorTemplate,
			"No tool calls found in the response. Every response MUST include at least one tool call.",
			false,
			finishReason,
		)
		if err != nil {
			return nil, err
		}
		return nil, core.NewFormatError(msg)
	}

	actions := make([]core.Action, 0, len(toolCalls))
	for _, tc := range toolCalls {
		var errMsgs []string
		var args map[string]any
		if err := json.Unmarshal([]byte(tc.Function.Arguments), &args); err != nil {
			errMsgs = append(errMsgs, fmt.Sprintf("Error parsing tool call arguments: %v.", err))
		}
		if tc.Function.Name != "bash" {
			errMsgs = append(errMsgs, fmt.Sprintf("Unknown tool '%s'.", tc.Function.Name))
		}
		cmd, hasCmd := args["command"].(string)
		if !hasCmd {
			errMsgs = append(errMsgs, "Missing 'command' argument in bash tool call.")
		}
		if len(errMsgs) > 0 {
			msg, err := renderFormatError(formatErrorTemplate, strings.Join(errMsgs, " "), true, finishReason)
			if err != nil {
				return nil, err
			}
			return nil, core.NewFormatError(msg)
		}
		actions = append(actions, core.Action{Command: cmd, ToolCallID: tc.ID})
	}
	return actions, nil
}

func renderFormatError(tmpl, errText string, hasToolCalls bool, finishReason string) (core.Message, error) {
	data := map[string]any{
		"error":          errText,
		"has_tool_calls": hasToolCalls,
		"finish_reason":  finishReason,
		"actions":        []string{},
	}
	content, err := utils.RenderTemplate(tmpl, data)
	if err != nil {
		content = errText
	}
	return core.Message{
		Role:    "user",
		Content: content,
		Extra:   map[string]any{"interrupt_type": "FormatError"},
	}, nil
}

// FormatToolCallObservationMessages formats execution outputs into tool/user observation messages.
func FormatToolCallObservationMessages(
	actions []core.Action,
	outputs []core.ExecOutput,
	observationTemplate string,
	templateVars map[string]any,
	multimodalRegex ...string,
) ([]core.Message, error) {
	mmRegex := ""
	if len(multimodalRegex) > 0 {
		mmRegex = multimodalRegex[0]
	}

	notExecuted := core.ExecOutput{
		Output:        "",
		ReturnCode:    -1,
		ExceptionInfo: "action was not executed",
	}

	results := make([]core.Message, 0, len(actions))
	for i, action := range actions {
		out := notExecuted
		if i < len(outputs) {
			out = outputs[i]
		}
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
		if blocks, err := ExpandContentString(content, mmRegex); err == nil && len(blocks) > 0 {
			extra["content_parts"] = blocks
		}

		msg := core.Message{
			Role:    "user",
			Content: content,
			Extra:   extra,
		}
		if action.ToolCallID != "" {
			msg.Role = "tool"
			msg.ToolCallID = action.ToolCallID
		}
		results = append(results, msg)
	}
	return results, nil
}

// GetContentString extracts human-readable display text from a Message.
func GetContentString(msg core.Message) string {
	var parts []string
	if msg.Content != "" {
		parts = append(parts, formatObservationText(msg.Content))
	} else if msg.Extra != nil {
		if rawParts, ok := msg.Extra["content_parts"].([]map[string]any); ok {
			for _, p := range rawParts {
				if t, ok := p["text"].(string); ok && t != "" {
					parts = append(parts, t)
				}
			}
		}
	}
	for _, tc := range msg.ToolCalls {
		var args map[string]any
		if err := json.Unmarshal([]byte(tc.Function.Arguments), &args); err == nil {
			if cmd, ok := args["command"].(string); ok {
				parts = append(parts, "```\n"+cmd+"\n```")
				continue
			}
		}
		parts = append(parts, "```\n"+tc.Function.Arguments+"\n```")
	}
	return strings.Join(parts, "\n\n")
}

func formatObservationText(content string) string {
	var data map[string]any
	if err := json.Unmarshal([]byte(content), &data); err == nil {
		if _, ok := data["returncode"]; ok {
			var lines []string
			for k, v := range data {
				lines = append(lines, fmt.Sprintf("<%s>\n%v", k, v))
			}
			return strings.Join(lines, "\n")
		}
	}
	return content
}
