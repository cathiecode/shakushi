package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/peterh/liner"
)

func main()                        { os.Exit(run()) }
func fail(code int, err error) int { fmt.Fprintln(os.Stderr, err); return code }

func run() int {
	var commands []string
	var a agent
	var verbose bool
	var prompt string
	once := false
	flag.Func("c", "run one prompt and exit", func(s string) error { prompt = s; once = true; return nil })
	flag.Func("tool", "external tool with fixed arguments (repeatable)", func(s string) error { commands = append(commands, s); return nil })
	path := flag.String("config", "", "JSON configuration file")
	model := flag.String("model", "", "model name (overrides inference.model and OPENAI_MODEL)")
	system := flag.String("system", "", "literal system prompt")
	summaryPrompt := flag.String("summary-prompt", "", "literal prompt for automatic summaries")
	flag.IntVar(&a.steps, "max-steps", 20, "maximum API requests per turn")
	seconds := flag.Int64("tool-timeout", 60, "tool timeout in seconds")
	flag.BoolVar(&verbose, "verbose", false, "log steps and tool names")
	timestamp := flag.Bool("timestamp", false, "prefix user messages with the local turn start time (RFC 3339)")
	version := flag.Bool("version", false, "show version")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "Usage: shakushi [options] [-c prompt | prompt-file]")
		flag.PrintDefaults()
	}
	flag.Parse()
	if *version {
		fmt.Println("shakushi 0.1.0")
		return 0
	}
	cfg, err := loadConfig(*path, commands)
	if err != nil {
		return fail(2, err)
	}
	flag.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "model":
			cfg.Inference.Model = *model
		case "system":
			cfg.System = system
		case "summary-prompt":
			cfg.Compaction.SummaryPrompt = *summaryPrompt
		case "max-steps":
			cfg.Steps = a.steps
		case "tool-timeout":
			cfg.Timeout = *seconds
		case "verbose":
			cfg.Verbose = verbose
		case "timestamp":
			cfg.Timestamp = *timestamp
		}
	})
	a.steps = cfg.Steps
	a.timestamp = cfg.Timestamp
	if cfg.Verbose {
		a.trace = os.Stderr
	}
	a.contextSize = cfg.Compaction.ContextSize
	a.folding = cfg.Compaction.foldConfig
	a.summaryThreshold, a.summaryPrompt = cfg.Compaction.SummaryThreshold, cfg.Compaction.SummaryPrompt
	const maxTimeoutSeconds = int64((1<<63 - 1) / time.Second)
	switch {
	case flag.NArg() > 1:
		return fail(2, errors.New("expected at most one prompt file; place options before the file"))
	case once && flag.NArg() == 1:
		return fail(2, errors.New("cannot combine -c with a prompt file"))
	case a.steps < 1:
		return fail(2, errors.New("--max-steps must be at least 1"))
	case cfg.Timeout < 1:
		return fail(2, errors.New("--tool-timeout must be at least 1 second"))
	case cfg.Timeout > maxTimeoutSeconds:
		return fail(2, fmt.Errorf("--tool-timeout must not exceed %d seconds", maxTimeoutSeconds))
	}
	if flag.NArg() == 1 {
		data, err := os.ReadFile(flag.Arg(0))
		if err != nil {
			return fail(2, fmt.Errorf("cannot read prompt file: %w", err))
		}
		prompt = string(data)
		once = true
	}
	timeout := time.Duration(cfg.Timeout) * time.Second
	a.model = cfg.Inference.Model
	a.attachments = cfg.Experimental.Attachments
	a.additionalParams = cfg.Inference.AdditionalParams
	if cfg.Inference.APIKey != nil {
		a.key = *cfg.Inference.APIKey
	}
	base := cfg.Inference.BaseURL
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.RawQuery != "" || u.Fragment != "" {
		return fail(2, errors.New("invalid inference.base_url or OPENAI_BASE_URL"))
	}
	a.url = base + "/chat/completions"
	if a.model == "" {
		return fail(2, errors.New("set --model, inference.model or OPENAI_MODEL"))
	}
	var promptText string
	if cfg.Observation.DB != "" {
		store, err := newBoltStore(cfg.Observation)
		if err != nil {
			return fail(1, err)
		}
		if err := a.enableObservations(store); err != nil {
			return fail(1, err)
		}
		promptText = defaultObservationPrompt
	}
	if cfg.System != nil {
		promptText = *cfg.System
	}
	if promptText != "" {
		a.history = []any{object{"role": "system", "content": promptText}}
	}
	if err := a.registerTools(cfg.Tools, timeout); err != nil {
		if errors.Is(err, context.Canceled) {
			return fail(130, errors.New("interrupted"))
		}
		return fail(2, err)
	}
	if _, err := liner.TerminalMode(); err != nil {
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			return fail(1, err)
		}
		if len(data) > 0 && prompt != "" {
			prompt += "\n\n"
		}
		prompt += string(data)
		once = true
	}
	if once {
		return a.execute(prompt)
	}
	restore, err := prepareREPL()
	if err != nil {
		return fail(1, err)
	}
	defer restore()
	line := liner.NewLiner()
	defer line.Close()
	line.SetCtrlCAborts(true)
	for {
		s, err := line.Prompt("> ")
		if errors.Is(err, io.EOF) {
			return 0
		}
		if errors.Is(err, liner.ErrPromptAborted) {
			return 130
		}
		if err != nil {
			return fail(1, err)
		}
		if strings.TrimSpace(s) == "" {
			continue
		}
		line.AppendHistory(s)
		a.execute(s)
	}
}

func (a *agent) registerTools(commands []toolCommand, timeout time.Duration) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	for _, command := range commands {
		t := execTool{
			command: command, timeout: timeout, attachments: a.attachments,
			diagnostics: os.Stderr, trace: a.trace, observing: a.observations != nil,
		}
		if err := a.register(ctx, t); err != nil {
			if errors.Is(err, errToolDescription) {
				return fmt.Errorf("%s: %w", command[0], err)
			}
			return err
		}
	}
	return ctx.Err()
}

func (a *agent) execute(prompt string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	answer, err := a.turn(ctx, prompt)
	switch {
	case ctx.Err() != nil:
		return fail(130, errors.New("interrupted"))
	case errors.Is(err, errSteps):
		return fail(3, err)
	case err != nil:
		return fail(1, err)
	}
	fmt.Println(answer)
	return 0
}
