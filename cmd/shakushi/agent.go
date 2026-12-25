package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

type object = map[string]any
type agent struct {
	attachments      *attachmentConfig
	additionalParams map[string]json.RawMessage
	observations     *observations
	summaryThreshold float64
	summaryPrompt    string
	summaryCooldown  int
	folding          foldConfig
	url, model, key  string
	tools            map[string]Tool
	defs             []object
	history          []any
	contextSize      int
	bytesPerToken    float64
	steps            int
	timestamp        bool
	trace            io.Writer
}

var errSteps = errors.New("maximum steps reached")
var client = &http.Client{Timeout: 300 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (a *agent) complete(ctx context.Context, messages []any, defs []object, inputBytes int) (json.RawMessage, error) {
	messages, hasImages := imageMessages(messages)
	body := object{"model": a.model, "messages": messages}
	for key, value := range a.additionalParams {
		body[key] = value
	}
	if len(defs) > 0 {
		body["tools"] = defs
	}
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", a.url, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if a.key != "" {
		req.Header.Set("Authorization", "Bearer "+a.key)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("API %s: %s", resp.Status, msg)
	}
	var result struct {
		Usage struct {
			PromptTokens int `json:"prompt_tokens"`
		}
		Choices []struct {
			Message json.RawMessage
			Finish  string `json:"finish_reason"`
		}
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}
	if len(result.Choices) == 0 {
		return nil, errors.New("API returned no choices")
	}
	if tokens := result.Usage.PromptTokens; tokens > 0 && inputBytes > 0 && !hasImages {
		a.bytesPerToken = float64(inputBytes) / float64(tokens)
		tracef(a.trace, "[usage] %d prompt tokens (%.2f bytes/token)", tokens, a.bytesPerToken)
	}
	choice := result.Choices[0]
	if choice.Finish == "length" || choice.Finish == "content_filter" {
		return nil, fmt.Errorf("incomplete response: %s", choice.Finish)
	}
	return choice.Message, nil
}

func (a *agent) turn(ctx context.Context, prompt string) (string, error) {
	if a.timestamp {
		prompt = "[" + time.Now().Format(time.RFC3339) + "]\n" + prompt
	}
	// Commit only complete turns so interrupted tool calls cannot corrupt history.
	messages := append([]any(nil), a.history...)
	messages = append(messages, object{"role": "user", "content": prompt})
	for step := 1; step <= a.steps; step++ {
		inputBytes := 0
		if a.contextSize > 0 {
			var err error
			messages, inputBytes, err = a.compact(ctx, messages, &step)
			if err != nil {
				return "", err
			}
		}
		tracef(a.trace, "[step %d] %s", step, a.model)
		if a.summaryCooldown > 0 {
			a.summaryCooldown--
		}
		raw, err := a.complete(ctx, messages, a.defs, inputBytes)
		if err != nil {
			return "", err
		}
		var m struct {
			Role    string
			Content *string
			Calls   []struct {
				ID       string
				Function struct{ Name, Arguments string }
			} `json:"tool_calls"`
		}
		if json.Unmarshal(raw, &m) != nil || m.Role != "assistant" {
			return "", errors.New("invalid assistant message")
		}
		messages = append(messages, raw)
		if len(m.Calls) == 0 {
			if m.Content == nil {
				return "", errors.New("missing assistant content")
			}
			a.history = messages
			return *m.Content, nil
		}
		for _, c := range m.Calls {
			if c.ID == "" {
				return "", errors.New("missing tool call ID")
			}
			tracef(a.trace, "[tool] %s", c.Function.Name)
			output, err := a.call(ctx, c.Function.Name, c.Function.Arguments)
			if err != nil {
				return "", err
			}
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			messages = append(messages, object{"role": "tool", "tool_call_id": c.ID, "content": output})
			if len(output.images) > 0 {
				trimImages(messages, a.attachments.MaxTotalBytes)
			}
		}
	}
	return "", errSteps
}

// A nil writer disables verbose tracing. CLI diagnostics remain independent.
func tracef(w io.Writer, format string, args ...any) {
	if w != nil {
		fmt.Fprintf(w, format+"\n", args...)
	}
}
