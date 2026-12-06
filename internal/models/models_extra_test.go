package models

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"chisel/internal/core"
)

func TestTextbasedModel(t *testing.T) {
	m, err := NewModel("", map[string]any{
		"model_class": "openrouter_textbased",
		"model_name":  "anthropic/claude-sonnet-4-5",
		"api_key":     "test-key",
	})
	if err != nil {
		t.Fatalf("NewModel: %v", err)
	}
	tm := m.(*TextbasedModel)
	tm.Client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		if _, hasTools := payload["tools"]; hasTools {
			t.Fatalf("textbased model should not send tools")
		}
		return jsonHTTPResponse(http.StatusOK, `{
			"choices": [{
				"message": {"role": "assistant", "content": "THOUGHT: check\n`+"```"+`chisel_bash_command\nls -la\n`+"```"+`"},
				"finish_reason": "stop"
			}],
			"usage": {"prompt_tokens": 5, "completion_tokens": 5, "cost": 0.001}
		}`), nil
	})

	msg, err := tm.Query([]core.Message{{Role: "user", Content: "hi"}})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	actions := msg.Extra["actions"].([]core.Action)
	if len(actions) != 1 || actions[0].Command != "ls -la" {
		t.Fatalf("unexpected actions: %+v", actions)
	}
}

func TestResponseAPIModel(t *testing.T) {
	var capturedPath string
	var capturedInput []any

	m, err := NewModel("", map[string]any{
		"model_class": "openrouter_response",
		"model_name":  "openai/gpt-5-mini",
		"api_key":     "test-key",
	})
	if err != nil {
		t.Fatalf("NewModel: %v", err)
	}
	rm := m.(*ResponseAPIModel)
	rm.Client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		capturedPath = r.URL.Path
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		capturedInput, _ = payload["input"].([]any)
		return jsonHTTPResponse(http.StatusOK, `{
			"status": "completed",
			"output": [
				{"type": "message", "role": "assistant", "content": [{"type": "output_text", "text": "checking"}]},
				{"type": "function_call", "call_id": "fc_1", "name": "bash", "arguments": "{\"command\":\"pwd\"}"}
			],
			"usage": {"input_tokens": 10, "output_tokens": 5, "cost": 0.002}
		}`), nil
	})

	sysMsg := rm.FormatMessage("system", "you are helpful", nil)
	msg, err := rm.Query([]core.Message{sysMsg})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if capturedPath != "/api/v1/responses" {
		t.Fatalf("unexpected endpoint path: %q", capturedPath)
	}
	if len(capturedInput) != 1 {
		t.Fatalf("expected 1 input item, got %d", len(capturedInput))
	}
	obs, err := rm.FormatObservationMessages(msg, []core.ExecOutput{{Output: "/tmp\n", ReturnCode: 0}}, nil)
	if err != nil {
		t.Fatalf("FormatObservationMessages: %v", err)
	}
	if len(obs) != 1 || obs[0].ToolCallID != "fc_1" {
		t.Fatalf("unexpected obs: %+v", obs)
	}
}

func TestPortkeyAndRequestyAndRouletteModels(t *testing.T) {
	t.Setenv("PORTKEY_API_KEY", "pk-test")
	t.Setenv("REQUESTY_API_KEY", "rq-test")

	pm, err := NewModel("", map[string]any{
		"model_class": "portkey",
		"model_name":  "gpt-4o",
		"provider":    "openai",
	})
	if err != nil {
		t.Fatalf("Portkey NewModel: %v", err)
	}
	if pm.(*PortkeyModel).behavior.extraHeaders["x-portkey-api-key"] != "pk-test" {
		t.Fatalf("missing portkey header")
	}

	reqModel, err := NewModel("", map[string]any{
		"model_class": "requesty",
		"model_name":  "openai/gpt-4o",
	})
	if err != nil {
		t.Fatalf("Requesty NewModel: %v", err)
	}
	if reqModel.(*RequestyModel).Config.APIBase != defaultRequestyAPIBase {
		t.Fatalf("unexpected requesty base: %q", reqModel.(*RequestyModel).Config.APIBase)
	}

	im, err := NewModel("", map[string]any{
		"model_class": "interleaving",
		"model_kwargs": []map[string]any{
			{"model_class": "deterministic", "outputs": []string{"echo 1"}},
			{"model_class": "deterministic", "outputs": []string{"echo 2"}},
		},
	})
	if err != nil {
		t.Fatalf("Interleaving NewModel: %v", err)
	}
	m1, err := im.Query(nil)
	if err != nil {
		t.Fatalf("im.Query 1: %v", err)
	}
	m2, err := im.Query(nil)
	if err != nil {
		t.Fatalf("im.Query 2: %v", err)
	}
	if m1.Extra["actions"].([]core.Action)[0].Command != "echo 1" || m2.Extra["actions"].([]core.Action)[0].Command != "echo 2" {
		t.Fatalf("unexpected interleaving outputs")
	}
}

func TestMultimodalAnthropicAndPricing(t *testing.T) {
	blocks, err := ExpandContentString(
		"before <CHISEL_MULTIMODAL_CONTENT><CONTENT_TYPE>image_url</CONTENT_TYPE>https://example.com/a.png</CHISEL_MULTIMODAL_CONTENT> after",
		DefaultMultimodalRegex,
	)
	if err != nil || len(blocks) != 3 {
		t.Fatalf("unexpected multimodal blocks: %v %+v", err, blocks)
	}

	reordered := ReorderAnthropicThinkingBlocks([]map[string]any{
		{
			"role": "assistant",
			"content": []map[string]any{
				{"type": "text", "text": "hello"},
				{"type": "thinking", "thinking": "..."},
			},
		},
	})
	firstBlock := reordered[0]["content"].([]map[string]any)[0]
	if firstBlock["type"] != "thinking" {
		t.Fatalf("expected thinking block first, got %+v", firstBlock)
	}

	cost, ok := EstimateTokenCost("openai/gpt-4o", 1000, 500, "")
	if !ok || cost <= 0 {
		t.Fatalf("expected positive estimated cost, got %v %v", cost, ok)
	}

	_, err = ParseRegexActions("no command here", "", "", "stop")
	var fmtErr *core.FormatError
	if !errors.As(err, &fmtErr) {
		t.Fatalf("expected FormatError, got %v", err)
	}
}
