package models

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"chisel/internal/core"
	"chisel/internal/utils"
)

// BashToolResponseAPI returns the flat Responses API tool schema for bash.
func BashToolResponseAPI() map[string]any {
	return map[string]any{
		"type":        "function",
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
	}
}

func FinishReasonFromResponsesAPI(status, incompleteReason string) string {
	if status != "incomplete" {
		return status
	}
	if incompleteReason == "max_output_tokens" {
		return "length"
	}
	return status
}

func ParseToolCallActionsResponse(output []map[string]any, finishReason, formatErrorTemplate string) ([]core.Action, error) {
	var toolCalls []map[string]any
	for _, item := range output {
		if t, _ := item["type"].(string); t == "function_call" {
			toolCalls = append(toolCalls, item)
		}
	}
	if len(toolCalls) == 0 {
		errText := renderResponseFormatErrorText(
			formatErrorTemplate,
			"No tool calls found in the response. Every response MUST include at least one tool call.",
			false,
			finishReason,
		)
		return nil, core.NewFormatError(responseFormatErrorMessage(errText))
	}

	actions := make([]core.Action, 0, len(toolCalls))
	for _, tc := range toolCalls {
		var errMsgs []string
		rawArgs, _ := tc["arguments"].(string)
		if rawArgs == "" {
			rawArgs = "{}"
		}
		var args map[string]any
		if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
			errMsgs = append(errMsgs, fmt.Sprintf("Error parsing tool call arguments: %v.", err))
		}
		name, _ := tc["name"].(string)
		if name != "bash" {
			errMsgs = append(errMsgs, fmt.Sprintf("Unknown tool '%s'.", name))
		}
		cmd, hasCmd := args["command"].(string)
		if !hasCmd {
			errMsgs = append(errMsgs, "Missing 'command' argument in bash tool call.")
		}
		if len(errMsgs) > 0 {
			errText := renderResponseFormatErrorText(formatErrorTemplate, strings.Join(errMsgs, " "), true, finishReason)
			return nil, core.NewFormatError(responseFormatErrorMessage(errText))
		}
		callID, _ := tc["call_id"].(string)
		if callID == "" {
			callID, _ = tc["id"].(string)
		}
		actions = append(actions, core.Action{Command: cmd, ToolCallID: callID})
	}
	return actions, nil
}

func renderResponseFormatErrorText(tmpl, errText string, hasToolCalls bool, finishReason string) string {
	rendered, err := utils.RenderTemplate(tmpl, map[string]any{
		"error":          errText,
		"has_tool_calls": hasToolCalls,
		"finish_reason":  finishReason,
		"actions":        []string{},
	})
	if err != nil {
		return errText
	}
	return rendered
}

func responseFormatErrorMessage(errText string) core.Message {
	return core.Message{
		Role:    "user",
		Content: errText,
		Extra: map[string]any{
			"interrupt_type": "FormatError",
			"response_item": map[string]any{
				"type":    "message",
				"role":    "user",
				"content": []map[string]any{{"type": "input_text", "text": errText}},
			},
		},
	}
}

// ResponseAPIModel implements OpenAI/OpenRouter/Portkey stateless Responses API models.
type ResponseAPIModel struct {
	*OpenAICompatModel
}

func NewResponseAPIModel(cfg OpenAICompatConfig, backend string) (*ResponseAPIModel, error) {
	var base *OpenAICompatModel
	switch backend {
	case "openrouter":
		base = NewOpenRouterModel(cfg).OpenAICompatModel
		base.behavior.modelType = "models.OpenRouterResponseModel"
	case "portkey":
		pm, err := NewPortkeyModel(cfg)
		if err != nil {
			return nil, err
		}
		base = pm.OpenAICompatModel
		base.behavior.modelType = "models.PortkeyResponseAPIModel"
	default:
		base = NewOpenAICompatModel(cfg)
		base.behavior.modelType = "models.LitellmResponseModel"
	}
	return &ResponseAPIModel{OpenAICompatModel: base}, nil
}

type responsesAPIResponse struct {
	Status            string `json:"status"`
	IncompleteDetails struct {
		Reason string `json:"reason"`
	} `json:"incomplete_details"`
	Output []map[string]any `json:"output"`
	Usage  struct {
		InputTokens  int     `json:"input_tokens"`
		OutputTokens int     `json:"output_tokens"`
		PromptTokens int     `json:"prompt_tokens"`
		Cost         float64 `json:"cost"`
	} `json:"usage"`
}

func (m *ResponseAPIModel) prepareInputItems(messages []core.Message) []map[string]any {
	var items []map[string]any
	for _, msg := range messages {
		if msg.Extra != nil {
			if respOutput, ok := msg.Extra["response_output"].([]map[string]any); ok {
				for _, item := range respOutput {
					copied := utils.DeepCopyMap(item)
					delete(copied, "extra")
					items = append(items, copied)
				}
				continue
			}
			if respItem, ok := msg.Extra["response_item"].(map[string]any); ok {
				items = append(items, utils.DeepCopyMap(respItem))
				continue
			}
		}
		items = append(items, map[string]any{
			"type":    "message",
			"role":    msg.Role,
			"content": []map[string]any{{"type": "input_text", "text": msg.Content}},
		})
	}
	return items
}

func (m *ResponseAPIModel) Query(messages []core.Message) (core.Message, error) {
	payload := utils.DeepCopyMap(m.Config.ModelKwargs)
	delete(payload, "drop_params")
	payload["model"] = m.apiModelName()
	payload["input"] = m.prepareInputItems(messages)
	payload["tools"] = []any{BashToolResponseAPI()}

	rawResp, err := m.doRawWithRetry("/responses", payload)
	if err != nil {
		return core.Message{}, err
	}
	var parsed responsesAPIResponse
	if err := json.Unmarshal(rawResp, &parsed); err != nil {
		return core.Message{}, fmt.Errorf("decode responses API output: %w", err)
	}

	inTok := parsed.Usage.InputTokens
	if inTok == 0 {
		inTok = parsed.Usage.PromptTokens
	}
	cost, err := m.computeAndTrackCost(parsed.Usage.Cost, inTok, parsed.Usage.OutputTokens)
	if err != nil {
		return core.Message{}, err
	}

	finishReason := FinishReasonFromResponsesAPI(parsed.Status, parsed.IncompleteDetails.Reason)
	actions, err := ParseToolCallActionsResponse(parsed.Output, finishReason, m.Config.FormatErrorTemplate)
	if err != nil {
		var fmtErr *core.FormatError
		if errors.As(err, &fmtErr) && len(fmtErr.Messages) > 0 {
			if fmtErr.Messages[0].Extra == nil {
				fmtErr.Messages[0].Extra = make(map[string]any)
			}
			fmtErr.Messages[0].Extra["cost"] = cost
			fmtErr.Messages[0].Extra["response"] = json.RawMessage(rawResp)
		}
		return core.Message{}, err
	}

	text, toolCalls := extractResponseDisplay(parsed.Output)
	return core.Message{
		Role:      "assistant",
		Content:   text,
		ToolCalls: toolCalls,
		Extra: map[string]any{
			"actions":         actions,
			"response_output": parsed.Output,
			"response":        json.RawMessage(rawResp),
			"cost":            cost,
			"timestamp":       float64(time.Now().UnixNano()) / 1e9,
		},
	}, nil
}

func extractResponseDisplay(output []map[string]any) (string, []core.ToolCall) {
	var texts []string
	var tcs []core.ToolCall
	for _, item := range output {
		switch item["type"] {
		case "message":
			if contents, ok := item["content"].([]any); ok {
				for _, c := range contents {
					if cm, ok := c.(map[string]any); ok {
						if txt, ok := cm["text"].(string); ok && txt != "" {
							texts = append(texts, txt)
						}
					}
				}
			}
		case "function_call":
			callID, _ := item["call_id"].(string)
			if callID == "" {
				callID, _ = item["id"].(string)
			}
			name, _ := item["name"].(string)
			args, _ := item["arguments"].(string)
			tcs = append(tcs, core.ToolCall{
				ID:   callID,
				Type: "function",
				Function: core.ToolFunction{
					Name:      name,
					Arguments: args,
				},
			})
		}
	}
	return strings.Join(texts, "\n\n"), tcs
}

func (m *ResponseAPIModel) FormatMessage(role, content string, extra map[string]any) core.Message {
	ex := utils.DeepCopyMap(extra)
	ex["response_item"] = map[string]any{
		"type":    "message",
		"role":    role,
		"content": []map[string]any{{"type": "input_text", "text": content}},
	}
	return core.Message{Role: role, Content: content, Extra: ex}
}

func (m *ResponseAPIModel) FormatObservationMessages(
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
		content, err := utils.RenderTemplate(m.Config.ObservationTemplate, vars)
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
		if action.ToolCallID != "" {
			extra["response_item"] = map[string]any{
				"type":    "function_call_output",
				"call_id": action.ToolCallID,
				"output":  content,
			}
			results = append(results, core.Message{
				Role:       "tool",
				ToolCallID: action.ToolCallID,
				Content:    content,
				Extra:      extra,
			})
		} else {
			extra["response_item"] = map[string]any{
				"type":    "message",
				"role":    "user",
				"content": []map[string]any{{"type": "input_text", "text": content}},
			}
			results = append(results, core.Message{
				Role:    "user",
				Content: content,
				Extra:   extra,
			})
		}
	}
	return results, nil
}
