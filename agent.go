package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

type object = map[string]any
type agent struct {
	url, model, key string
	tools           map[string]tool
	defs            []object
	history         []any
	steps           int
	timeout         time.Duration
	verbose         bool
}

var errSteps = errors.New("maximum steps reached")
var client = &http.Client{Timeout: 300 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (a *agent) complete(ctx context.Context, messages []any) (json.RawMessage, error) {
	body := object{"model": a.model, "messages": messages}
	if len(a.defs) > 0 {
		body["tools"] = a.defs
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
	choice := result.Choices[0]
	if choice.Finish == "length" || choice.Finish == "content_filter" {
		return nil, fmt.Errorf("incomplete response: %s", choice.Finish)
	}
	return choice.Message, nil
}

func (a *agent) turn(ctx context.Context, prompt string) (string, error) {
	// Commit only complete turns so interrupted tool calls cannot corrupt history.
	messages := append(a.history, object{"role": "user", "content": prompt})
	for step := 1; step <= a.steps; step++ {
		if a.verbose {
			fmt.Fprintf(os.Stderr, "[step %d] %s\n", step, a.model)
		}
		raw, err := a.complete(ctx, messages)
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
			if a.verbose {
				fmt.Fprintln(os.Stderr, "[tool]", c.Function.Name)
			}
			output := a.call(ctx, c.Function.Name, c.Function.Arguments)
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			messages = append(messages, object{"role": "tool", "tool_call_id": c.ID, "content": output})
		}
	}
	return "", errSteps
}
