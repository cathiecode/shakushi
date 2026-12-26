// Command search_file searches UTF-8 files for shakushi.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

const maxBytes = (64 << 10) - 128 // Leave room for the continuation message.

type request struct {
	Path       string   `json:"path"`
	Query      string   `json:"query"`
	Regex      bool     `json:"regex"`
	IgnoreCase bool     `json:"ignoreCase"`
	Include    []string `json:"include"`
	Offset     int      `json:"offset"`
	Limit      int      `json:"limit"`
	Exclude    []string `json:"exclude"`
}

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string, in io.Reader, out io.Writer) error {
	flags := flag.NewFlagSet("search_file", flag.ContinueOnError)
	observe := flags.Bool("observe", false, "emit a shakushi observation key")
	dir := flags.String("root", "", "required root directory")
	name := flags.String("name", "search_file", "tool name")
	desc := flags.String("description", "Search UTF-8 files recursively. Returns path:line: text once per matching line. Continue with the indicated offset.", "tool description")
	size := flags.Int("max-bytes", 60<<10, "maximum bytes of results per response")
	fileSize := flags.Int64("max-file-bytes", 8<<20, "maximum file size in bytes")
	lineSize := flags.Int("max-line-bytes", 1024, "maximum displayed bytes per matching line, including ellipses")
	if err := flags.Parse(args); err != nil {
		return err
	}
	sub := flags.Arg(0)
	if *dir == "" || flags.NArg() != 1 || (sub != "describe" && sub != "call") {
		return errors.New("usage: search_file --root DIR [options] describe|call")
	}
	if *size < 1 || *size > maxBytes {
		return fmt.Errorf("--max-bytes must be between 1 and %d", maxBytes)
	}
	if *fileSize < 1 || *fileSize == 1<<63-1 {
		return errors.New("invalid --max-file-bytes")
	}
	if *lineSize < 10 {
		return errors.New("--max-line-bytes must be at least 10")
	}
	if !regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`).MatchString(*name) {
		return errors.New("invalid tool name")
	}
	root, err := os.OpenRoot(*dir)
	if err != nil {
		return err
	}
	defer root.Close()
	if sub == "describe" {
		*desc += fmt.Sprintf(" Skips symlinks, binary files and files over %d bytes. Long lines are clipped to %d bytes.", *fileSize, *lineSize)
		return json.NewEncoder(out).Encode(map[string]any{
			"name": *name, "description": *desc,
			"parameters": map[string]any{
				"type": "object", "required": []string{"query"}, "additionalProperties": false,
				"properties": map[string]any{
					"path":       map[string]any{"type": "string", "description": "Relative directory path (default .)"},
					"query":      map[string]any{"type": "string", "minLength": 1, "description": "Literal text or Go regular expression when regex is true"},
					"regex":      map[string]any{"type": "boolean", "default": false},
					"ignoreCase": map[string]any{"type": "boolean", "default": false, "description": "Ignore case in query only"},
					"include":    map[string]any{"type": "array", "items": map[string]string{"type": "string"}, "description": "Case-sensitive Go path.Match globs for file base names. Empty matches all."},
					"offset":     map[string]any{"type": "integer", "minimum": 1, "description": "First matching line (1-based, default 1)"},
					"limit":      map[string]any{"type": "integer", "minimum": 1, "description": "Maximum matching lines (default 100)"},
					"exclude":    map[string]any{"type": "array", "items": map[string]string{"type": "string"}, "description": "Case-sensitive Go path.Match globs for base names at every level. Matching directories are skipped."},
				},
			},
		})
	}
	req := &request{Path: ".", Offset: 1, Limit: 100}
	dec := json.NewDecoder(in)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return err
	}
	if req == nil || dec.Decode(new(any)) != io.EOF {
		return errors.New("expected one JSON object")
	}

	if req.Query == "" || req.Offset < 1 || req.Limit < 1 {
		return errors.New("expected a nonempty query and positive offset and limit")
	}
	for kind, patterns := range map[string][]string{"include": req.Include, "exclude": req.Exclude} {
		for _, pattern := range patterns {
			if _, err := path.Match(pattern, ""); err != nil {
				return fmt.Errorf("invalid %s pattern %q: %w", kind, pattern, err)
			}
		}
	}
	pattern := req.Query
	if !req.Regex {
		pattern = regexp.QuoteMeta(pattern)
	}
	if req.IgnoreCase {
		pattern = "(?i)" + pattern
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return err
	}
	if !filepath.IsLocal(req.Path) {
		return errors.New("expected a local relative directory")
	}
	start := filepath.ToSlash(filepath.Clean(req.Path))
	// A caller may explicitly name a link or a directory below one.
	current := "."
	for _, part := range strings.Split(start, "/") {
		current = path.Join(current, part)
		info, err := root.Lstat(current)
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%s is not a directory or is a symlink", current)
		}
	}
	if *observe {
		*size = min(*size, (64<<10)-256)
	}

	req.Path = start
	tree := root.FS()
	p := page{req: req, budget: *size, lineSize: *lineSize, re: re}
	err = fs.WalkDir(tree, start, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name != start && matches(req.Exclude, d.Name()) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || len(req.Include) > 0 && !matches(req.Include, d.Name()) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Size() > *fileSize {
			p.skipped++
			return nil
		}
		return p.search(tree, name, *fileSize)
	})
	if err != nil {
		return err
	}
	if p.written == 0 {
		p.buf.WriteString("[No matches on this page]\n")
	}
	if p.skipped > 0 {
		fmt.Fprintf(&p.buf, "[Skipped files: %d]\n", p.skipped)
	}
	if p.more {
		fmt.Fprintf(&p.buf, "[More matches available. Next offset: %d]\n", p.seen)
	}
	if *observe {
		key, _ := json.Marshal([]any{req, *size, *fileSize, *lineSize})
		fmt.Fprintf(out, "@17beac95-1546-4a08-9497-d4aac0f14db1-Shakushi-Observation-Key: search:%x\n", sha256.Sum256(key))
	}
	_, err = p.buf.WriteTo(out)
	return err
}

func matches(patterns []string, name string) bool {
	for _, pattern := range patterns {
		if ok, _ := path.Match(pattern, name); ok {
			return true
		}
	}
	return false
}

type page struct {
	req                                      *request
	re                                       *regexp.Regexp
	budget, lineSize, seen, written, skipped int
	more                                     bool
	buf                                      bytes.Buffer
}

func (p *page) search(tree fs.FS, name string, maxFile int64) error {
	f, err := tree.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	// Validate the entire file before counting any matches toward the offset.
	data, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil {
		return err
	}
	if int64(len(data)) > maxFile || bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		p.skipped++
		return nil
	}
	for n := 1; len(data) > 0; n++ {
		var line []byte
		line, data, _ = bytes.Cut(data, []byte("\n"))
		line = bytes.TrimSuffix(line, []byte("\r"))
		hit := p.re.FindIndex(line)
		if hit == nil {
			continue
		}
		p.seen++
		if p.seen < p.req.Offset {
			continue
		}
		if p.written == p.req.Limit {
			p.more = true
			return fs.SkipAll
		}
		prefix := fmt.Sprintf("%s:%d: ", name, n)
		limit := min(p.lineSize, p.budget-len(prefix)-1)
		if limit < 0 || limit < 10 && len(line) > limit {
			if p.written == 0 {
				return fmt.Errorf("match %d exceeds --max-bytes; skip with offset %d", p.seen, p.seen+1)
			}
			p.more = true
			return fs.SkipAll
		}
		text := clip(line, hit[0], hit[1], limit)
		if p.buf.Len()+len(prefix)+len(text)+1 > p.budget {
			p.more = true
			return fs.SkipAll
		}
		p.buf.WriteString(prefix)
		p.buf.Write(text)
		p.buf.WriteByte('\n')
		p.written++
	}
	return nil
}

// Reserve both ellipses and at least one complete UTF-8 rune (limit >= 10).
func clip(line []byte, start, end, limit int) []byte {
	if len(line) <= limit {
		return line
	}
	width := limit - 6
	left := max(0, start-max(0, width-(end-start))/2)
	left = min(left, len(line)-width)
	for left < start && !utf8.RuneStart(line[left]) {
		left++
	}
	right := min(len(line), left+width)
	if left <= 3 {
		left = 0
		right = limit - 3
	}
	if left > 0 && len(line)-right <= 3 {
		right = len(line)
		left = len(line) - (limit - 3)
		for left < start && !utf8.RuneStart(line[left]) {
			left++
		}
	}
	for right < len(line) && !utf8.RuneStart(line[right]) {
		right--
	}
	out := make([]byte, 0, limit)
	if left > 0 {
		out = append(out, "..."...)
	}
	out = append(out, line[left:right]...)
	if right < len(line) {
		out = append(out, "..."...)
	}
	return out
}
