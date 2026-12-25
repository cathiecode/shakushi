package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"math"
)

const (
	attachmentHeader = "@17beac95-1546-4a08-9497-d4aac0f14db1-Shakushi-Attachment:"
	jpegPrefix       = "data:image/jpeg;base64,"
)

type attachmentConfig struct {
	MaxBytes      int `json:"max_bytes"`
	MaxTotalBytes int `json:"max_total_bytes"`
}

// Separate attachment lines before applying the ordinary 64 KiB text cap.
// Keep draining even a rejected line, so its tail cannot become prompt text.
type toolOutput struct {
	capped
	remaining     int
	sawAttachment bool
	images        []string
	problem       string
	line          bytes.Buffer
	overflow      bool
}

func (w *toolOutput) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		chunk, rest, complete := bytes.Cut(p, []byte{'\n'})
		p = rest
		// Buffer only enough for the text cap or one attachment plus framing.
		const framing = len(attachmentHeader) + len(jpegPrefix) + 2
		room := min(max(limit, w.remaining), math.MaxInt-framing) + framing - w.line.Len()
		if len(chunk) > room {
			w.overflow = true
			chunk = chunk[:room]
		}
		w.line.Write(chunk)
		if complete {
			w.finishLine(true)
		}
	}
	return n, nil
}

func (w *toolOutput) finishLine(newline bool) {
	defer w.line.Reset()
	overflow := w.overflow
	w.overflow = false
	value, ok := bytes.CutPrefix(w.line.Bytes(), []byte(attachmentHeader))
	if !ok {
		w.capped.Write(w.line.Bytes())
		if newline {
			w.capped.Write([]byte{'\n'})
		}
		return
	}
	w.sawAttachment = true
	if w.problem != "" {
		return
	}
	value = bytes.TrimSuffix(value, []byte{'\r'})
	value = bytes.TrimPrefix(value, []byte(" "))
	payload, valid := bytes.CutPrefix(value, []byte(jpegPrefix))
	switch {
	case overflow || len(payload) > w.remaining:
		w.problem = "attachment byte limit exceeded"
	case !valid || len(payload) == 0:
		w.problem = "expected a JPEG data URL"
	default:
		w.remaining -= len(payload)
		w.images = append(w.images, string(value))
	}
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
