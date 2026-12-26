package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"unicode/utf8"
)

type searchRequest struct {
	Path       string   `json:"path"`
	Query      string   `json:"query"`
	Regex      bool     `json:"regex"`
	IgnoreCase bool     `json:"ignoreCase"`
	Include    []string `json:"include"`
	Offset     int      `json:"offset"`
	Limit      int      `json:"limit"`
	Exclude    []string `json:"exclude"`
}

func (c *command) runSearch(args []string, in io.Reader, out io.Writer) error {
	observe := c.Bool("observe", false, "emit a shakushi observation key")

	size := c.Int("max-bytes", 60<<10, "maximum bytes of results per response")
	fileSize := c.Int64("max-file-bytes", 8<<20, "maximum file size in bytes")
	lineSize := c.Int("max-line-bytes", 1024, "maximum displayed bytes per matching line, including ellipses")
	root, err := c.open(args, "search_file", "Search UTF-8 files recursively. Returns path:line: text once per matching line. Continue with the indicated offset.")
	if err != nil {
		return err
	}
	defer root.Close()
	if *size < 1 || *size > maxBytes {
		return fmt.Errorf("--max-bytes must be between 1 and %d", maxBytes)
	}
	if *fileSize < 1 || *fileSize == 1<<63-1 {
		return errors.New("invalid --max-file-bytes")
	}
	if *lineSize < 10 {
		return errors.New("--max-line-bytes must be at least 10")
	}

	if c.action == "describe" {
		c.desc += fmt.Sprintf(" Skips symlinks, binary files and files over %d bytes. Long lines are clipped to %d bytes.", *fileSize, *lineSize)
		return json.NewEncoder(out).Encode(map[string]any{
			"name": c.name, "description": c.desc,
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
	req := &searchRequest{Path: ".", Offset: 1, Limit: 100}
	if err := decode(in, &req); err != nil {
		return err
	}
	if req == nil {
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
	start, err := directory(root, req.Path)
	if err != nil {
		return err
	}
	if *observe {
		*size = min(*size, (64<<10)-256)
	}

	req.Path = start
	tree := root.FS()
	p := searchPage{req: req, budget: *size, lineSize: *lineSize, re: re}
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
		fmt.Fprintf(out, observationHeader+"search:%x\n", sha256.Sum256(key))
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

type searchPage struct {
	req                                      *searchRequest
	re                                       *regexp.Regexp
	budget, lineSize, seen, written, skipped int
	more                                     bool
	buf                                      bytes.Buffer
}

func (p *searchPage) search(tree fs.FS, name string, maxFile int64) error {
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
