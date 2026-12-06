package models

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"chisel/internal/core"
	"chisel/internal/utils"
)

// ResolveModelName selects the model name from explicit arg, config map, or CHISEL_MODEL_NAME.
func ResolveModelName(inputModelName string, cfg map[string]any) (string, error) {
	if inputModelName != "" {
		return inputModelName, nil
	}
	if cfg != nil {
		if v, ok := cfg["model_name"].(string); ok && v != "" {
			return v, nil
		}
	}
	if env := os.Getenv("CHISEL_MODEL_NAME"); env != "" {
		return env, nil
	}
	return "", fmt.Errorf("no default model set (pass -m/--model or set CHISEL_MODEL_NAME)")
}

// NewModel constructs a core.Model from a config map.
func NewModel(inputModelName string, cfg map[string]any) (core.Model, error) {
	c := utils.DeepCopyMap(cfg)
	modelClass, _ := c["model_class"].(string)
	delete(c, "model_class")

	isMetaModel := modelClass == "roulette" || modelClass == "interleaving"
	if modelClass != "deterministic" && !isMetaModel {
		resolvedName, err := ResolveModelName(inputModelName, c)
		if err != nil {
			return nil, err
		}
		c["model_name"] = resolvedName

		if modelClass == "" && strings.HasPrefix(strings.ToLower(resolvedName), "openrouter/") {
			modelClass = "openrouter"
		}
		if _, hasCache := c["set_cache_control"]; !hasCache && isAnthropicModel(resolvedName) {
			c["set_cache_control"] = "default_end"
		}
	}

	rawJSON, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}

	switch modelClass {
	case "", "openai_compat", "litellm":
		var modelCfg OpenAICompatConfig
		if err := json.Unmarshal(rawJSON, &modelCfg); err != nil {
			return nil, fmt.Errorf("invalid openai_compat model config: %w", err)
		}
		return NewOpenAICompatModel(modelCfg), nil
	case "litellm_textbased", "openai_compat_textbased":
		var modelCfg OpenAICompatConfig
		if err := json.Unmarshal(rawJSON, &modelCfg); err != nil {
			return nil, fmt.Errorf("invalid textbased model config: %w", err)
		}
		return NewTextbasedModel(modelCfg, modelCfg.ActionRegex, false), nil
	case "litellm_response", "openai_compat_response":
		var modelCfg OpenAICompatConfig
		if err := json.Unmarshal(rawJSON, &modelCfg); err != nil {
			return nil, fmt.Errorf("invalid response model config: %w", err)
		}
		return NewResponseAPIModel(modelCfg, "openai")
	case "openrouter":
		var modelCfg OpenAICompatConfig
		if err := json.Unmarshal(rawJSON, &modelCfg); err != nil {
			return nil, fmt.Errorf("invalid openrouter model config: %w", err)
		}
		return NewOpenRouterModel(modelCfg), nil
	case "openrouter_textbased":
		var modelCfg OpenAICompatConfig
		if err := json.Unmarshal(rawJSON, &modelCfg); err != nil {
			return nil, fmt.Errorf("invalid openrouter_textbased model config: %w", err)
		}
		return NewTextbasedModel(modelCfg, modelCfg.ActionRegex, true), nil
	case "openrouter_response":
		var modelCfg OpenAICompatConfig
		if err := json.Unmarshal(rawJSON, &modelCfg); err != nil {
			return nil, fmt.Errorf("invalid openrouter_response model config: %w", err)
		}
		return NewResponseAPIModel(modelCfg, "openrouter")
	case "portkey":
		var modelCfg OpenAICompatConfig
		if err := json.Unmarshal(rawJSON, &modelCfg); err != nil {
			return nil, fmt.Errorf("invalid portkey model config: %w", err)
		}
		return NewPortkeyModel(modelCfg)
	case "portkey_response":
		var modelCfg OpenAICompatConfig
		if err := json.Unmarshal(rawJSON, &modelCfg); err != nil {
			return nil, fmt.Errorf("invalid portkey_response model config: %w", err)
		}
		return NewResponseAPIModel(modelCfg, "portkey")
	case "requesty":
		var modelCfg OpenAICompatConfig
		if err := json.Unmarshal(rawJSON, &modelCfg); err != nil {
			return nil, fmt.Errorf("invalid requesty model config: %w", err)
		}
		return NewRequestyModel(modelCfg), nil
	case "roulette":
		var rCfg RouletteModelConfig
		if err := json.Unmarshal(rawJSON, &rCfg); err != nil {
			return nil, fmt.Errorf("invalid roulette model config: %w", err)
		}
		return NewRouletteModel(rCfg, false)
	case "interleaving":
		var rCfg RouletteModelConfig
		if err := json.Unmarshal(rawJSON, &rCfg); err != nil {
			return nil, fmt.Errorf("invalid interleaving model config: %w", err)
		}
		return NewRouletteModel(rCfg, true)
	case "deterministic":
		var detCfg DeterministicConfig
		if err := json.Unmarshal(rawJSON, &detCfg); err != nil {
			return nil, fmt.Errorf("invalid deterministic model config: %w", err)
		}
		return NewDeterministicModel(detCfg), nil
	default:
		return nil, fmt.Errorf("unknown model class: %q", modelClass)
	}
}
