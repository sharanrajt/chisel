package models

import (
	"encoding/json"
	"os"
	"strings"
)

type modelPriceEntry struct {
	InputCostPerToken  float64 `json:"input_cost_per_token"`
	OutputCostPerToken float64 `json:"output_cost_per_token"`
}

var builtinModelPrices = map[string]modelPriceEntry{
	"gpt-4o":                       {InputCostPerToken: 2.5e-6, OutputCostPerToken: 10e-6},
	"gpt-4o-mini":                  {InputCostPerToken: 0.15e-6, OutputCostPerToken: 0.6e-6},
	"gpt-4.1":                      {InputCostPerToken: 2.0e-6, OutputCostPerToken: 8.0e-6},
	"gpt-4.1-mini":                 {InputCostPerToken: 0.4e-6, OutputCostPerToken: 1.6e-6},
	"gpt-5-mini":                   {InputCostPerToken: 0.25e-6, OutputCostPerToken: 2.0e-6},
	"claude-sonnet-4-5-20250929":   {InputCostPerToken: 3.0e-6, OutputCostPerToken: 15.0e-6},
	"claude-opus-4-6-20260205":     {InputCostPerToken: 5.0e-6, OutputCostPerToken: 25.0e-6},
	"claude-3-5-sonnet-20241022":   {InputCostPerToken: 3.0e-6, OutputCostPerToken: 15.0e-6},
	"gemini-2.5-pro":               {InputCostPerToken: 1.25e-6, OutputCostPerToken: 10.0e-6},
	"gemini-2.5-flash":             {InputCostPerToken: 0.3e-6, OutputCostPerToken: 2.5e-6},
	"gemini-3-pro-preview":         {InputCostPerToken: 2.0e-6, OutputCostPerToken: 12.0e-6},
}

// EstimateTokenCost estimates USD cost using an optional LiteLLM-compatible JSON registry
// or built-in fallback token prices.
func EstimateTokenCost(modelName string, promptTokens, completionTokens int, registryPath string) (float64, bool) {
	if promptTokens == 0 && completionTokens == 0 {
		return 0, false
	}
	if registryPath == "" {
		registryPath = os.Getenv("LITELLM_MODEL_REGISTRY_PATH")
	}

	candidates := modelLookupCandidates(modelName)

	if registryPath != "" {
		if raw, err := os.ReadFile(registryPath); err == nil {
			var reg map[string]modelPriceEntry
			if json.Unmarshal(raw, &reg) == nil {
				for _, name := range candidates {
					if p, ok := reg[name]; ok && (p.InputCostPerToken > 0 || p.OutputCostPerToken > 0) {
						return float64(promptTokens)*p.InputCostPerToken + float64(completionTokens)*p.OutputCostPerToken, true
					}
				}
			}
		}
	}

	for _, name := range candidates {
		if p, ok := builtinModelPrices[strings.ToLower(name)]; ok {
			return float64(promptTokens)*p.InputCostPerToken + float64(completionTokens)*p.OutputCostPerToken, true
		}
	}
	return 0, false
}

func modelLookupCandidates(modelName string) []string {
	out := []string{modelName}
	if _, rest, ok := strings.Cut(modelName, "/"); ok {
		out = append(out, rest)
	}
	return out
}
