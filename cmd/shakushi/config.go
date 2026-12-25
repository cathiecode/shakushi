package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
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

type compactionConfig struct {
	foldConfig
	SummaryThreshold float64 `json:"summary_threshold"`
	SummaryPrompt    string  `json:"summary_prompt"`
	ContextSize      int     `json:"context_size"`
}

const chatCompletions = "openai-chat-completions"

type inferenceConfig struct {
	Type             string                     `json:"type"`
	Model            string                     `json:"model"`
	BaseURL          string                     `json:"base_url"`
	APIKey           *string                    `json:"api_key"`
	AdditionalParams map[string]json.RawMessage `json:"additional_params"`
}

type config struct {
	Experimental struct {
		Attachments *attachmentConfig `json:"attachments"`
	} `json:"experimental"`
	Inference   inferenceConfig   `json:"inference"`
	Compaction  compactionConfig  `json:"compaction"`
	Observation observationConfig `json:"observation"`
	System      *string           `json:"system"`
	Steps       int               `json:"max_steps"`
	Timeout     int64             `json:"tool_timeout"`
	Verbose     bool              `json:"verbose"`
	Tools       []tool            `json:"tools"`
}

func loadConfig(path string, commands []string) (config, error) {
	envBase := strings.TrimRight(os.Getenv("OPENAI_BASE_URL"), "/")
	if envBase == "" {
		envBase = "https://api.openai.com/v1"
	}
	cfg := config{
		Observation: observationConfig{MaxAge: 604800, MaxEntries: 1000},
		Compaction:  compactionConfig{foldConfig: defaultFolding(), SummaryThreshold: 0.8},
		Steps:       20, Timeout: 60,
		Inference: inferenceConfig{Type: chatCompletions, Model: os.Getenv("OPENAI_MODEL"), BaseURL: envBase},
	}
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
		// Expand only JSON tool arguments and the DB path, before CLI overrides.
		absolute, err := filepath.Abs(path)
		if err != nil {
			return cfg, fmt.Errorf("resolve config path: %w", err)
		}
		dir := filepath.Dir(absolute)
		expand := func(value string) string {
			return strings.ReplaceAll(value, "${configDir}", dir)
		}
		cfg.Observation.DB = expand(cfg.Observation.DB)
		for _, command := range cfg.Tools {
			for i, arg := range command {
				command[i] = expand(arg)
			}
		}
	}
	if images := cfg.Experimental.Attachments; images != nil {
		if images.MaxBytes == 0 {
			images.MaxBytes = 1 << 20
		}
		if images.MaxTotalBytes == 0 {
			images.MaxTotalBytes = 4 << 20
		}
		if images.MaxBytes < 1 || images.MaxTotalBytes < images.MaxBytes {
			return cfg, fmt.Errorf("experimental.attachments: expected 0 < max_bytes <= max_total_bytes")
		}
	}
	if cfg.Observation.MaxAge < 1 || cfg.Observation.MaxEntries < 1 {
		return cfg, fmt.Errorf("observation.max_age and observation.max_entries must be positive")
	}
	if cfg.Compaction.ContextSize < 0 {
		return cfg, fmt.Errorf("compaction.context_size must be non-negative")
	}
	if cfg.Compaction.Target < 0 || cfg.Compaction.Target >= cfg.Compaction.Threshold || cfg.Compaction.Threshold > 1 {
		return cfg, fmt.Errorf("compaction: expected 0 <= fold_target < fold_threshold <= 1")
	}
	if cfg.Compaction.KeepSteps < 0 {
		return cfg, fmt.Errorf("compaction.keep_steps must be non-negative")
	}
	if cfg.Compaction.SummaryThreshold != 0 && (cfg.Compaction.SummaryThreshold < cfg.Compaction.Threshold || cfg.Compaction.SummaryThreshold > 1) {
		return cfg, fmt.Errorf("compaction: expected summary_threshold = 0 or fold_threshold <= summary_threshold <= 1")
	}
	api := &cfg.Inference
	if api.Type != chatCompletions {
		return cfg, fmt.Errorf("unsupported inference.type %q (expected %q)", api.Type, chatCompletions)
	}
	for _, key := range []string{"model", "messages", "tools", "stream"} {
		if _, ok := api.AdditionalParams[key]; ok {
			return cfg, fmt.Errorf("inference.additional_params.%s is reserved by shakushi", key)
		}
	}
	api.BaseURL = strings.TrimRight(api.BaseURL, "/")
	if api.APIKey == nil && api.BaseURL == envBase {
		key := os.Getenv("OPENAI_API_KEY")
		api.APIKey = &key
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
