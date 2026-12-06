package models

import (
	"fmt"

	"chisel/internal/utils"
)

// SetCacheControl adds Anthropic-style ephemeral cache_control markers to the last message.
// Supported modes: "" (disabled) or "default_end".
func SetCacheControl(messages []map[string]any, mode string) ([]map[string]any, error) {
	if mode == "" {
		return messages, nil
	}
	if mode != "default_end" {
		return nil, fmt.Errorf("invalid set_cache_control mode: %q (expected \"default_end\")", mode)
	}
	if len(messages) == 0 {
		return messages, nil
	}

	out := make([]map[string]any, len(messages))
	for i, msg := range messages {
		copied := utils.DeepCopyMap(msg)
		delete(copied, "cache_control")
		if i == len(messages)-1 {
			applyCacheControl(copied)
		}
		out[i] = copied
	}
	return out, nil
}

func applyCacheControl(entry map[string]any) {
	ephemeral := map[string]any{"type": "ephemeral"}
	role, _ := entry["role"].(string)
	content, _ := entry["content"].(string)

	// Assistant tool-only messages (empty text) and tool result messages attach cache_control at top level.
	if content == "" || role == "tool" {
		entry["cache_control"] = ephemeral
		return
	}

	entry["content"] = []map[string]any{
		{
			"type":          "text",
			"text":          content,
			"cache_control": ephemeral,
		},
	}
}
