package models

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"chisel/internal/core"
	"chisel/internal/utils"
)

const (
	defaultFormatErrorTemplate = "{{.error}}"
	defaultObservationTemplate = `{{- if .output.exception_info}}<exception>{{.output.exception_info}}</exception>
{{end -}}<returncode>{{.output.returncode}}</returncode>
<output>
{{.output.output}}</output>`
)

type OpenAICompatConfig struct {
	ModelName               string         `json:"model_name" yaml:"model_name"`
	APIBase                 string         `json:"api_base" yaml:"api_base"`
	APIKey                  string         `json:"api_key" yaml:"api_key"`
	Provider                string         `json:"provider" yaml:"provider"`
	ModelKwargs             map[string]any `json:"model_kwargs" yaml:"model_kwargs"`
	SetCacheControl         string         `json:"set_cache_control" yaml:"set_cache_control"`
	CostTracking            string         `json:"cost_tracking" yaml:"cost_tracking"`
	FormatErrorTemplate     string         `json:"format_error_template" yaml:"format_error_template"`
	ObservationTemplate     string         `json:"observation_template" yaml:"observation_template"`
	MultimodalRegex         string         `json:"multimodal_regex" yaml:"multimodal_regex"`
	ActionRegex             string         `json:"action_regex" yaml:"action_regex"`
	LitellmModelRegistry    string         `json:"litellm_model_registry" yaml:"litellm_model_registry"`
	LitellmModelNameOveride string         `json:"litellm_model_name_override" yaml:"litellm_model_name_override"`
	TimeoutSeconds          int            `json:"timeout_seconds" yaml:"timeout_seconds"`
	MaxRetries              int            `json:"max_retries" yaml:"max_retries"`
}

type chatChoice struct {
	Message struct {
		Role      string          `json:"role"`
		Content   string          `json:"content"`
		ToolCalls []core.ToolCall `json:"tool_calls"`
	} `json:"message"`
	FinishReason string `json:"finish_reason"`
}

type chatCompletionResponse struct {
	Choices []chatChoice `json:"choices"`
	Usage   struct {
		PromptTokens     int     `json:"prompt_tokens"`
		CompletionTokens int     `json:"completion_tokens"`
		InputTokens      int     `json:"input_tokens"`
		OutputTokens     int     `json:"output_tokens"`
		TotalTokens      int     `json:"total_tokens"`
		Cost             float64 `json:"cost"`
	} `json:"usage"`
}

type providerBehavior struct {
	keepProviderPrefix bool
	includeUsage       bool
	requireCost        bool
	disableTools       bool
	modelType          string
	missingKeyHint     string
	extraHeaders       map[string]string
	parseActions       func(choice chatChoice, rawResp []byte) ([]core.Action, error)
}

type OpenAICompatModel struct {
	Config   OpenAICompatConfig
	Client   *http.Client
	behavior providerBehavior
}

func NewOpenAICompatModel(cfg OpenAICompatConfig) *OpenAICompatModel {
	applyCommonModelDefaults(&cfg)
	resolveProviderDefaults(&cfg)
	return &OpenAICompatModel{
		Config: cfg,
		Client: &http.Client{Timeout: time.Duration(cfg.TimeoutSeconds) * time.Second},
		behavior: providerBehavior{
			modelType:      "models.OpenAICompatModel",
			missingKeyHint: "Set OPENAI_API_KEY or CHISEL_API_KEY in your environment or global .env.",
		},
	}
}

func applyCommonModelDefaults(cfg *OpenAICompatConfig) {
	if cfg.FormatErrorTemplate == "" {
		cfg.FormatErrorTemplate = defaultFormatErrorTemplate
	}
	if cfg.ObservationTemplate == "" {
		cfg.ObservationTemplate = defaultObservationTemplate
	}
	if cfg.CostTracking == "" {
		if env := os.Getenv("CHISEL_COST_TRACKING"); env != "" {
			cfg.CostTracking = env
		} else {
			cfg.CostTracking = "default"
		}
	}
	if cfg.TimeoutSeconds <= 0 {
		cfg.TimeoutSeconds = 120
	}
	if cfg.MaxRetries <= 0 {
		cfg.MaxRetries = 5
	}
	if cfg.ModelKwargs == nil {
		cfg.ModelKwargs = make(map[string]any)
	}
}

func resolveProviderDefaults(cfg *OpenAICompatConfig) {
	if cfg.APIBase == "" {
		cfg.APIBase = os.Getenv("CHISEL_API_BASE")
	}
	if cfg.APIBase == "" {
		cfg.APIBase = os.Getenv("OPENAI_API_BASE")
	}
	lower := strings.ToLower(cfg.ModelName)
	switch {
	case strings.HasPrefix(lower, "gemini/"):
		if cfg.APIBase == "" {
			cfg.APIBase = "https://generativelanguage.googleapis.com/v1beta/openai"
		}
		if cfg.APIKey == "" {
			cfg.APIKey = os.Getenv("GEMINI_API_KEY")
		}
	case strings.HasPrefix(lower, "anthropic/"):
		if cfg.APIBase == "" {
			cfg.APIBase = "https://api.anthropic.com/v1"
		}
		if cfg.APIKey == "" {
			cfg.APIKey = os.Getenv("ANTHROPIC_API_KEY")
		}
	default:
		if cfg.APIBase == "" {
			cfg.APIBase = "https://api.openai.com/v1"
		}
	}
	if cfg.APIKey == "" {
		cfg.APIKey = os.Getenv("CHISEL_API_KEY")
	}
	if cfg.APIKey == "" {
		cfg.APIKey = os.Getenv("OPENAI_API_KEY")
	}
}

func (m *OpenAICompatModel) apiModelName() string {
	if m.behavior.keepProviderPrefix {
		return strings.TrimPrefix(m.Config.ModelName, "openrouter/")
	}
	for _, prefix := range []string{"openai/", "gemini/", "anthropic/"} {
		if strings.HasPrefix(strings.ToLower(m.Config.ModelName), prefix) {
			return m.Config.ModelName[len(prefix):]
		}
	}
	return m.Config.ModelName
}

type apiStatusError struct {
	StatusCode int
	Body       string
	Hint       string
}

func (e *apiStatusError) Error() string {
	if e.Hint != "" {
		return fmt.Sprintf("model API returned status %d (%s): %s", e.StatusCode, e.Hint, e.Body)
	}
	return fmt.Sprintf("model API returned status %d: %s", e.StatusCode, e.Body)
}

func (m *OpenAICompatModel) prepareAPIMessages(messages []core.Message) ([]map[string]any, error) {
	apiMsgs := make([]map[string]any, 0, len(messages))
	for _, msg := range messages {
		entry := map[string]any{
			"role":    msg.Role,
			"content": msg.Content,
		}
		if msg.Extra != nil {
			if parts, ok := msg.Extra["content_parts"]; ok && parts != nil {
				entry["content"] = parts
			}
		}
		if len(msg.ToolCalls) > 0 {
			entry["tool_calls"] = msg.ToolCalls
		}
		if msg.ToolCallID != "" {
			entry["tool_call_id"] = msg.ToolCallID
		}
		apiMsgs = append(apiMsgs, entry)
	}
	apiMsgs = ReorderAnthropicThinkingBlocks(apiMsgs)
	return SetCacheControl(apiMsgs, m.Config.SetCacheControl)
}

func (m *OpenAICompatModel) Query(messages []core.Message) (core.Message, error) {
	apiMsgs, err := m.prepareAPIMessages(messages)
	if err != nil {
		return core.Message{}, err
	}

	payload := utils.DeepCopyMap(m.Config.ModelKwargs)
	delete(payload, "drop_params")
	payload["model"] = m.apiModelName()
	payload["messages"] = apiMsgs
	if !m.behavior.disableTools {
		payload["tools"] = []any{BashToolDefinition()}
	}
	if m.behavior.includeUsage {
		if _, exists := payload["usage"]; !exists {
			payload["usage"] = map[string]any{"include": true}
		}
	}

	rawResp, err := m.doRawWithRetry("/chat/completions", payload)
	if err != nil {
		return core.Message{}, err
	}
	var parsedResp chatCompletionResponse
	if err := json.Unmarshal(rawResp, &parsedResp); err != nil {
		return core.Message{}, fmt.Errorf("decode response: %w", err)
	}
	if len(parsedResp.Choices) == 0 {
		return core.Message{}, fmt.Errorf("model returned empty choices: %s", string(rawResp))
	}

	cost, err := m.computeAndTrackCost(parsedResp.Usage.Cost, parsedResp.Usage.PromptTokens, parsedResp.Usage.CompletionTokens)
	if err != nil {
		return core.Message{}, err
	}

	choice := parsedResp.Choices[0]
	var actions []core.Action
	if m.behavior.parseActions != nil {
		actions, err = m.behavior.parseActions(choice, rawResp)
	} else {
		actions, err = ParseToolCallActions(choice.Message.ToolCalls, choice.FinishReason, m.Config.FormatErrorTemplate)
	}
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

	return core.Message{
		Role:      choice.Message.Role,
		Content:   choice.Message.Content,
		ToolCalls: choice.Message.ToolCalls,
		Extra: map[string]any{
			"actions":   actions,
			"response":  json.RawMessage(rawResp),
			"cost":      cost,
			"timestamp": float64(time.Now().UnixNano()) / 1e9,
		},
	}, nil
}

func (m *OpenAICompatModel) computeAndTrackCost(reportedCost float64, promptTokens, completionTokens int) (float64, error) {
	cost := reportedCost
	if cost <= 0 {
		modelForPrice := m.Config.LitellmModelNameOveride
		if modelForPrice == "" {
			modelForPrice = m.Config.ModelName
		}
		if est, ok := EstimateTokenCost(modelForPrice, promptTokens, completionTokens, m.Config.LitellmModelRegistry); ok {
			cost = est
		}
	}
	if m.behavior.requireCost && cost <= 0.0 && m.Config.CostTracking != "ignore_errors" {
		return 0, fmt.Errorf(
			"no valid cost information returned for model %q (got cost=%v). "+
				"Set cost_tracking: \"ignore_errors\" in your config or export CHISEL_COST_TRACKING=ignore_errors (e.g., for free/local models)",
			m.Config.ModelName,
			cost,
		)
	}
	if err := GlobalStats.Add(cost); err != nil {
		return 0, err
	}
	return cost, nil
}

func (m *OpenAICompatModel) doRawWithRetry(path string, payload map[string]any) ([]byte, error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	endpoint := strings.TrimRight(m.Config.APIBase, "/") + path

	var lastErr error
	for attempt := 0; attempt < m.Config.MaxRetries; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(1<<uint(attempt-1)) * time.Second)
		}
		req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		if m.Config.APIKey != "" {
			if _, hasPortkey := m.behavior.extraHeaders["x-portkey-api-key"]; !hasPortkey {
				req.Header.Set("Authorization", "Bearer "+m.Config.APIKey)
			}
		}
		for k, v := range m.behavior.extraHeaders {
			req.Header.Set(k, v)
		}

		resp, err := m.Client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		raw, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			continue
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return raw, nil
		}

		hint := ""
		if resp.StatusCode == 401 {
			hint = m.behavior.missingKeyHint
		}
		statusErr := &apiStatusError{StatusCode: resp.StatusCode, Body: string(raw), Hint: hint}
		if resp.StatusCode == 400 || resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode == 404 {
			return nil, statusErr
		}
		lastErr = statusErr
	}
	return nil, lastErr
}

func (m *OpenAICompatModel) FormatMessage(role, content string, extra map[string]any) core.Message {
	msg := core.Message{Role: role, Content: content, Extra: extra}
	if blocks, err := ExpandContentString(content, m.Config.MultimodalRegex); err == nil && len(blocks) > 0 {
		if msg.Extra == nil {
			msg.Extra = make(map[string]any)
		}
		msg.Extra["content_parts"] = blocks
	}
	return msg
}

func (m *OpenAICompatModel) FormatObservationMessages(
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
	return FormatToolCallObservationMessages(actions, outputs, m.Config.ObservationTemplate, templateVars, m.Config.MultimodalRegex)
}

func (m *OpenAICompatModel) GetTemplateVars() map[string]any {
	return map[string]any{
		"model_name":       m.Config.ModelName,
		"api_base":         m.Config.APIBase,
		"multimodal_regex": m.Config.MultimodalRegex,
	}
}

func (m *OpenAICompatModel) Serialize() map[string]any {
	safeCfg := m.Config
	if safeCfg.APIKey != "" {
		safeCfg.APIKey = "***"
	}
	modelType := m.behavior.modelType
	if modelType == "" {
		modelType = "models.OpenAICompatModel"
	}
	return map[string]any{
		"info": map[string]any{
			"config": map[string]any{
				"model":      safeCfg,
				"model_type": modelType,
			},
		},
	}
}
