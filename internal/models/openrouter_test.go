package models

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"chisel/internal/core"
)

type roundTripFunc func(req *http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func jsonHTTPResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewBufferString(body)),
	}
}

func TestOpenRouterModelQueryAndCost(t *testing.T) {
	var capturedPayload map[string]any
	var capturedAuth string
	var capturedURL string

	m, err := NewModel("", map[string]any{
		"model_class": "openrouter",
		"model_name":  "openrouter/anthropic/claude-sonnet-4-5",
		"api_key":     "or-test-key",
	})
	if err != nil {
		t.Fatalf("NewModel: %v", err)
	}

	orModel, ok := m.(*OpenRouterModel)
	if !ok {
		t.Fatalf("expected *OpenRouterModel, got %T", m)
	}
	orModel.Client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		capturedURL = r.URL.String()
		capturedAuth = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&capturedPayload); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		return jsonHTTPResponse(http.StatusOK, `{
			"choices": [{
				"message": {
					"role": "assistant",
					"content": "",
					"tool_calls": [{
						"id": "call_1",
						"type": "function",
						"function": {"name": "bash", "arguments": "{\"command\":\"ls -la\"}"}
					}]
				},
				"finish_reason": "tool_calls"
			}],
			"usage": {"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15, "cost": 0.0042}
		}`), nil
	})

	msg, err := orModel.Query([]core.Message{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: "list files"},
	})
	if err != nil {
		t.Fatalf("Query failed: %v", err)
	}

	if capturedURL != "https://openrouter.ai/api/v1/chat/completions" {
		t.Fatalf("unexpected request URL: %q", capturedURL)
	}
	if capturedAuth != "Bearer or-test-key" {
		t.Fatalf("unexpected Authorization header: %q", capturedAuth)
	}
	if capturedPayload["model"] != "anthropic/claude-sonnet-4-5" {
		t.Fatalf("expected stripped openrouter/ prefix, got %v", capturedPayload["model"])
	}
	usageCfg, ok := capturedPayload["usage"].(map[string]any)
	if !ok || usageCfg["include"] != true {
		t.Fatalf("expected usage.include=true in payload, got %v", capturedPayload["usage"])
	}
	msgs, _ := capturedPayload["messages"].([]any)
	lastMsg, _ := msgs[len(msgs)-1].(map[string]any)
	contentBlocks, ok := lastMsg["content"].([]any)
	if !ok || len(contentBlocks) != 1 {
		t.Fatalf("expected cache_control content block on last message, got %T %v", lastMsg["content"], lastMsg["content"])
	}
	if cost, _ := msg.Extra["cost"].(float64); cost != 0.0042 {
		t.Fatalf("expected cost 0.0042, got %v", msg.Extra["cost"])
	}
}

func TestOpenRouterMissingCostTracking(t *testing.T) {
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return jsonHTTPResponse(http.StatusOK, `{
			"choices": [{
				"message": {
					"role": "assistant",
					"content": "",
					"tool_calls": [{
						"id": "call_1",
						"type": "function",
						"function": {"name": "bash", "arguments": "{\"command\":\"pwd\"}"}
					}]
				},
				"finish_reason": "tool_calls"
			}],
			"usage": {"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15, "cost": 0}
		}`), nil
	})

	strictModel := NewOpenRouterModel(OpenAICompatConfig{
		ModelName: "meta-llama/llama-3.3-70b-instruct:free",
		APIKey:    "or-test-key",
	})
	strictModel.Client.Transport = transport
	if _, err := strictModel.Query([]core.Message{{Role: "user", Content: "hi"}}); err == nil {
		t.Fatal("expected error when cost=0 and cost_tracking=default")
	}

	ignoreModel := NewOpenRouterModel(OpenAICompatConfig{
		ModelName:    "meta-llama/llama-3.3-70b-instruct:free",
		APIKey:       "or-test-key",
		CostTracking: "ignore_errors",
	})
	ignoreModel.Client.Transport = transport
	if _, err := ignoreModel.Query([]core.Message{{Role: "user", Content: "hi"}}); err != nil {
		t.Fatalf("expected success with cost_tracking=ignore_errors, got: %v", err)
	}
}
