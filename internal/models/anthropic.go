package models

import "chisel/internal/utils"

func isAnthropicThinkingBlock(block any) bool {
	m, ok := block.(map[string]any)
	if !ok {
		return false
	}
	t, _ := m["type"].(string)
	return t == "thinking" || t == "redacted_thinking"
}

// ReorderAnthropicThinkingBlocks moves thinking/redacted_thinking blocks before other blocks
// in assistant messages to satisfy Anthropic API ordering rules.
func ReorderAnthropicThinkingBlocks(messages []map[string]any) []map[string]any {
	out := make([]map[string]any, len(messages))
	for i, msg := range messages {
		copied := utils.DeepCopyMap(msg)
		role, _ := copied["role"].(string)
		blocks, isBlocks := copied["content"].([]map[string]any)
		if !isBlocks {
			if rawSlice, ok := copied["content"].([]any); ok {
				for _, item := range rawSlice {
					if m, ok := item.(map[string]any); ok {
						blocks = append(blocks, m)
					}
				}
				isBlocks = len(blocks) > 0
			}
		}
		if role == "assistant" && isBlocks {
			var thinking []map[string]any
			var other []map[string]any
			for _, b := range blocks {
				if isAnthropicThinkingBlock(b) {
					thinking = append(thinking, b)
				} else {
					other = append(other, b)
				}
			}
			if len(thinking) > 0 {
				if len(other) == 0 {
					other = []map[string]any{{"type": "text", "text": ""}}
				}
				copied["content"] = append(thinking, other...)
			}
		}
		out[i] = copied
	}
	return out
}
