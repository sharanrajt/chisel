package models

import (
	"fmt"
	"net/http"
	"os"
	"time"
)

const (
	defaultPortkeyAPIBase  = "https://api.portkey.ai/v1"
	defaultRequestyAPIBase = "https://router.requesty.ai/v1"
)

// PortkeyModel routes chat completions through Portkey's OpenAI-compatible gateway.
type PortkeyModel struct {
	*OpenAICompatModel
}

func NewPortkeyModel(cfg OpenAICompatConfig) (*PortkeyModel, error) {
	applyCommonModelDefaults(&cfg)
	if cfg.APIBase == "" {
		cfg.APIBase = defaultPortkeyAPIBase
	}
	if cfg.APIKey == "" {
		cfg.APIKey = os.Getenv("PORTKEY_API_KEY")
	}
	if cfg.APIKey == "" {
		return nil, fmt.Errorf("PORTKEY_API_KEY is required for PortkeyModel")
	}

	headers := map[string]string{
		"x-portkey-api-key": cfg.APIKey,
	}
	if vkey := os.Getenv("PORTKEY_VIRTUAL_KEY"); vkey != "" {
		headers["x-portkey-virtual-key"] = vkey
	} else if cfg.Provider != "" {
		headers["x-portkey-provider"] = cfg.Provider
	}

	base := &OpenAICompatModel{
		Config: cfg,
		Client: &http.Client{Timeout: time.Duration(cfg.TimeoutSeconds) * time.Second},
		behavior: providerBehavior{
			keepProviderPrefix: true,
			modelType:          "models.PortkeyModel",
			missingKeyHint:     "Authentication failed. Set PORTKEY_API_KEY (and PORTKEY_VIRTUAL_KEY if needed).",
			extraHeaders:       headers,
		},
	}
	return &PortkeyModel{OpenAICompatModel: base}, nil
}

// RequestyModel routes chat completions through Requesty's router API.
type RequestyModel struct {
	*OpenAICompatModel
}

func NewRequestyModel(cfg OpenAICompatConfig) *RequestyModel {
	applyCommonModelDefaults(&cfg)
	if cfg.APIBase == "" {
		cfg.APIBase = defaultRequestyAPIBase
	}
	if cfg.APIKey == "" {
		cfg.APIKey = os.Getenv("REQUESTY_API_KEY")
	}
	if cfg.TimeoutSeconds == 120 {
		cfg.TimeoutSeconds = 60
	}

	headers := map[string]string{
		"HTTP-Referer": "https://github.com/SWE-agent/chisel",
		"X-Title":      "chisel",
	}

	base := &OpenAICompatModel{
		Config: cfg,
		Client: &http.Client{Timeout: time.Duration(cfg.TimeoutSeconds) * time.Second},
		behavior: providerBehavior{
			keepProviderPrefix: true,
			requireCost:        true,
			modelType:          "models.RequestyModel",
			missingKeyHint:     "Authentication failed. Set REQUESTY_API_KEY in your environment or global .env.",
			extraHeaders:       headers,
		},
	}
	return &RequestyModel{OpenAICompatModel: base}
}
