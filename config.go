package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
)

type foldConfig struct {
	Threshold float64 `json:"fold_threshold"`
	Target    float64 `json:"fold_target"`
	KeepSteps int     `json:"keep_steps"`
}

func defaultFolding() foldConfig {
	return foldConfig{Threshold: 0.6, Target: 0.4, KeepSteps: 2}
}

type config struct {
	observationConfig
	foldConfig
	SummaryThreshold float64 `json:"summary_threshold"`
	SummaryPrompt    string  `json:"summary_prompt"`
	ContextSize      int     `json:"context_size"`
	Model            string  `json:"model"`
	BaseURL          string  `json:"base_url"`
	APIKey           *string `json:"api_key"`
	System           *string `json:"system"`
	Steps            int     `json:"max_steps"`
	Timeout          int64   `json:"tool_timeout"`
	Verbose          bool    `json:"verbose"`
	Tools            []tool  `json:"tools"`
}

func loadConfig(path string, commands []string) (config, error) {
	envBase := strings.TrimRight(os.Getenv("OPENAI_BASE_URL"), "/")
	if envBase == "" {
		envBase = "https://api.openai.com/v1"
	}
	cfg := config{observationConfig: observationConfig{MaxAge: 604800, MaxEntries: 1000}, foldConfig: defaultFolding(), SummaryThreshold: 0.8, Steps: 20, Timeout: 60, Model: os.Getenv("OPENAI_MODEL"), BaseURL: envBase}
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
	if cfg.MaxAge < 1 || cfg.MaxEntries < 1 {
		return cfg, fmt.Errorf("observation_max_age and observation_max_entries must be positive")
	}
	if cfg.ContextSize < 0 {
		return cfg, fmt.Errorf("context_size must be non-negative")
	}
	if cfg.Target < 0 || cfg.Target >= cfg.Threshold || cfg.Threshold > 1 {
		return cfg, fmt.Errorf("expected 0 <= fold_target < fold_threshold <= 1")
	}
	if cfg.KeepSteps < 0 {
		return cfg, fmt.Errorf("keep_steps must be non-negative")
	}
	if cfg.SummaryThreshold != 0 && (cfg.SummaryThreshold < cfg.Threshold || cfg.SummaryThreshold > 1) {
		return cfg, fmt.Errorf("expected summary_threshold = 0 or fold_threshold <= summary_threshold <= 1")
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
