package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
)

type config struct {
	Model   string  `json:"model"`
	BaseURL string  `json:"base_url"`
	APIKey  *string `json:"api_key"`
	System  string  `json:"system"`
	Steps   int     `json:"max_steps"`
	Timeout int64   `json:"tool_timeout"`
	Verbose bool    `json:"verbose"`
	Tools   []tool  `json:"tools"`
}

func loadConfig(path string, commands []string) (config, error) {
	envBase := strings.TrimRight(os.Getenv("OPENAI_BASE_URL"), "/")
	if envBase == "" {
		envBase = "https://api.openai.com/v1"
	}
	cfg := config{Steps: 20, Timeout: 60, Model: os.Getenv("OPENAI_MODEL"), BaseURL: envBase}
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return cfg, err
		}
		data = bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))
		if len(data) == 0 || data[0] != '{' {
			return cfg, fmt.Errorf("%s: expected JSON object", path)
		}
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&cfg); err != nil {
			return cfg, fmt.Errorf("%s: %w", path, err)
		}
		if dec.Decode(new(any)) != io.EOF {
			return cfg, fmt.Errorf("%s: unexpected trailing data", path)
		}
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	if cfg.APIKey == nil && cfg.BaseURL == envBase {
		key := os.Getenv("OPENAI_API_KEY")
		cfg.APIKey = &key
	}
	if len(commands) > 0 {
		cfg.Tools = nil
		for _, s := range commands {
			args, err := split(s)
			if err != nil {
				return cfg, err
			}
			cfg.Tools = append(cfg.Tools, args)
		}
	}
	for i, t := range cfg.Tools {
		if len(t) == 0 || t[0] == "" {
			return cfg, fmt.Errorf("tools[%d]: missing executable", i)
		}
	}
	return cfg, nil
}
