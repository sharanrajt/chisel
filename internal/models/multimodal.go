package models

import (
	"fmt"
	"regexp"
	"strings"
)

// DefaultMultimodalRegex matches <CHISEL_MULTIMODAL_CONTENT><CONTENT_TYPE>...</CONTENT_TYPE>...</CHISEL_MULTIMODAL_CONTENT>.
const DefaultMultimodalRegex = `(?s)<CHISEL_MULTIMODAL_CONTENT><CONTENT_TYPE>(.+?)</CONTENT_TYPE>(.+?)</CHISEL_MULTIMODAL_CONTENT>`

// ExpandContentString expands multimodal tags in content into OpenAI content blocks.
// Returns nil if pattern is empty or no multimodal tags matched.
func ExpandContentString(content, pattern string) ([]map[string]any, error) {
	if pattern == "" || content == "" {
		return nil, nil
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, fmt.Errorf("invalid multimodal_regex %q: %w", pattern, err)
	}
	matches := re.FindAllStringSubmatchIndex(content, -1)
	if len(matches) == 0 {
		return nil, nil
	}

	var blocks []map[string]any
	lastEnd := 0
	for _, loc := range matches {
		if textBefore := content[lastEnd:loc[0]]; textBefore != "" {
			blocks = append(blocks, map[string]any{"type": "text", "text": textBefore})
		}
		contentType := strings.TrimSpace(content[loc[2]:loc[3]])
		extracted := strings.TrimSpace(content[loc[4]:loc[5]])
		if contentType == "image_url" {
			blocks = append(blocks, map[string]any{
				"type":      "image_url",
				"image_url": map[string]any{"url": extracted},
			})
		}
		lastEnd = loc[1]
	}
	if textAfter := content[lastEnd:]; textAfter != "" {
		blocks = append(blocks, map[string]any{"type": "text", "text": textAfter})
	}
	return blocks, nil
}
