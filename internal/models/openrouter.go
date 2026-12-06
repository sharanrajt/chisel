package models

import (
	"net/http"
	"os"
	"strings"
	"time"
)

const defaultOpenRouterAPIBase = "https://openrouter.ai/api/v1"

// OpenRouterModel implements OpenRouter chat completions with usage cost tracking,
// Anthropic cache control support, and OPENROUTER_API_KEY auth.
type OpenRouterModel struct {
	*OpenAICompatModel
}

func NewOpenRouterModel(cfg OpenAICompatConfig) *OpenRouterModel {
	applyCommonModelDefaults(&cfg)
	if cfg.APIBase == "" {
		cfg.APIBase = defaultOpenRouterAPIBase
	}
	if cfg.APIKey == "" {
		cfg.APIKey = os.Getenv("OPENROUTER_API_KEY")
	}
	if cfg.APIKey == "" {
		cfg.APIKey = os.Getenv("CHISEL_API_KEY")
	}
	if cfg.TimeoutSeconds == 120 {
		cfg.TimeoutSeconds = 60
	}

	headers := map[string]string{
		"X-Title": "chisel",
	}
	if ref := os.Getenv("OPENROUTER_HTTP_REFERER"); ref != "" {
		headers["HTTP-Referer"] = ref
	}

	base := &OpenAICompatModel{
		Config: cfg,
		Client: &http.Client{Timeout: time.Duration(cfg.TimeoutSeconds) * time.Second},
		behavior: providerBehavior{
			keepProviderPrefix: true,
			includeUsage:       true,
			requireCost:        true,
			modelType:          "models.OpenRouterModel",
			missingKeyHint:     "Authentication failed. Set OPENROUTER_API_KEY in your environment or global .env.",
			extraHeaders:       headers,
		},
	}
	return &OpenRouterModel{OpenAICompatModel: base}
}

func isAnthropicModel(modelName string) bool {
	lower := strings.ToLower(modelName)
	for _, kw := range []string{"anthropic", "sonnet", "opus", "claude"} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}
