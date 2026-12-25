package main

import (
	"bytes"
	"encoding/json"
	"maps"
)

type foldConfig struct {
	Threshold float64 `json:"fold_threshold"`
	Target    float64 `json:"fold_target"`
	KeepSteps int     `json:"keep_steps"`
}

func defaultFolding() foldConfig {
	return foldConfig{Threshold: 0.6, Target: 0.4, KeepSteps: 2}
}

const foldedOutput = "[Tool output folded]"

// fold returns the serialized size of messages and tools actually sent.
// Replace whole messages, never mutate maps shared with committed history.
func (a *agent) fold(messages []any) (int, error) {
	size, err := a.inputSize(messages)
	if err != nil {
		return 0, err
	}
	ratio := a.bytesPerToken
	if ratio == 0 {
		ratio = 2
	}
	budget := float64(a.contextSize) * ratio
	tracef(a.trace, "[context] %.0f / %d tokens (%.1f%% estimated)", float64(size)/ratio, a.contextSize, 100*float64(size)/budget)
	if float64(size) < a.folding.Threshold*budget {
		return size, nil
	}

	steps := toolSteps(messages)
	count, before := 0, size
	for i := 0; i < len(steps)-a.folding.KeepSteps && float64(size) >= a.folding.Target*budget; i++ {
		s := steps[i]
		group := messages[s.start:s.end]
		replacement := foldStep(group)
		if replacement == nil {
			continue
		}
		oldJSON, _ := json.Marshal(group)
		newJSON, err := json.Marshal(replacement)
		if err != nil {
			return 0, err
		}
		if saved := len(oldJSON) - len(newJSON); saved > 0 {
			copy(group, replacement)
			size -= saved
			count += len(group) - 1
		}
	}
	if count > 0 {
		tracef(a.trace, "[fold] %d tool calls, %d bytes saved, %.0f tokens estimated", count, before-size, float64(size)/ratio)
	}
	return size, nil
}

func foldStep(group []any) []any {
	raw, ok := group[0].(json.RawMessage)
	if !ok {
		return nil
	}
	// Preserve provider-specific fields, including numbers beyond float64 precision.
	var assistant object
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&assistant) != nil {
		return nil
	}
	calls, ok := assistant["tool_calls"].([]any)
	if !ok || len(calls) != len(group)-1 {
		return nil
	}
	next := make([]any, len(group))
	for i, item := range calls {
		call, _ := item.(object)
		fn, _ := call["function"].(object)
		result := group[i+1].(object)
		if fn == nil || call["id"] != result["tool_call_id"] {
			return nil
		}
		fn["arguments"] = "{}"
		reply := maps.Clone(result)
		reply["content"] = foldedOutput
		next[i+1] = reply
	}
	encoded, err := json.Marshal(assistant)
	if err != nil {
		return nil
	}
	next[0] = json.RawMessage(encoded)
	return next
}
func (a *agent) inputSize(messages []any) (int, error) {
	data, err := json.Marshal(messages)
	if err != nil {
		return 0, err
	}
	size := len(data)
	if len(a.defs) > 0 {
		defs, err := json.Marshal(a.defs)
		if err != nil {
			return 0, err
		}
		size += len(defs)
	}
	return size, nil
}

type step struct{ start, end int }

// Each contiguous block of tool replies belongs to the preceding assistant.
func toolSteps(messages []any) []step {
	var steps []step
	for i := 1; i < len(messages); {
		m, _ := messages[i].(object)
		if m["role"] != "tool" {
			i++
			continue
		}
		start := i - 1
		for i < len(messages) {
			result, _ := messages[i].(object)
			if result["role"] != "tool" {
				break
			}
			i++
		}
		steps = append(steps, step{start, i})
	}
	return steps
}
