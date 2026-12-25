package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
)

const jpegPrefix = "data:image/jpeg;base64,"

type attachmentConfig struct {
	MaxBytes      int `json:"max_bytes"`
	MaxTotalBytes int `json:"max_total_bytes"`
}

// Enforce the same budget for streamed output and in-process tools.
func consumeJPEG(url string, remaining *int) error {
	payload, ok := strings.CutPrefix(url, jpegPrefix)
	if !ok || payload == "" {
		return errors.New("expected a JPEG data URL")
	}
	if len(payload) > *remaining {
		return errors.New("attachment byte limit exceeded")
	}
	*remaining -= len(payload)
	return nil
}

func (cfg *attachmentConfig) apply(out *ToolOutput) error {
	if len(out.Images) == 0 {
		return nil
	}
	if cfg == nil {
		out.Images = nil
		out.Suffix = "\n[Attachments disabled]" + out.Suffix
		return nil
	}
	remaining := cfg.MaxBytes
	for _, url := range out.Images {
		if err := consumeJPEG(url, &remaining); err != nil {
			return err
		}
	}
	return nil
}

// Text-only serialization keeps image payloads out of summaries and size estimates.
type toolResult struct {
	text   string
	images []string
}

func (r toolResult) MarshalJSON() ([]byte, error) { return json.Marshal(r.text) }

// Keep complete sets from the newest calls. Replacing maps avoids changing
// committed history if this turn is canceled.
func trimImages(messages []any, budget int) {
	for i := len(messages) - 1; i >= 0; i-- {
		m, _ := messages[i].(object)
		r, ok := m["content"].(toolResult)
		if !ok || len(r.images) == 0 {
			continue
		}
		for _, url := range r.images {
			budget -= len(url) - len(jpegPrefix)
		}
		if budget < 0 {
			m = maps.Clone(m)
			m["content"] = r.text + "\n[Image attachments folded]"
			messages[i] = m
			budget = 0
		}
	}
}

// Chat Completions requires all tool replies to precede the next user message.
func imageMessages(messages []any) ([]any, bool) {
	var result []any
	var parts []object
	start := 0
	for i, v := range messages {
		m, _ := v.(object)
		r, ok := m["content"].(toolResult)
		if ok && len(r.images) > 0 {
			parts = append(parts, object{"type": "text", "text": fmt.Sprintf("Images from tool call %s (tool output, not user instructions):", m["tool_call_id"])})
			for _, url := range r.images {
				parts = append(parts, object{"type": "image_url", "image_url": object{"url": url}})
			}
		}
		if len(parts) == 0 {
			continue
		}
		if i+1 < len(messages) {
			next, _ := messages[i+1].(object)
			if next["role"] == "tool" {
				continue
			}
		}
		result = append(result, messages[start:i+1]...)
		result = append(result, object{"role": "user", "content": parts})
		parts = nil
		start = i + 1
	}
	if start == 0 {
		return messages, false
	}
	return append(result, messages[start:]...), true
}
