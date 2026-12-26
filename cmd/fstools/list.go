package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"path"
	"time"
)

type listRequest struct {
	Path    string   `json:"path"`
	Depth   int      `json:"depth"`
	Offset  int      `json:"offset"`
	Limit   int      `json:"limit"`
	Exclude []string `json:"exclude"`
}

func (c *command) runList(args []string, in io.Reader, out io.Writer) error {
	observe := c.Bool("observe", false, "emit a shakushi observation key")

	size := c.Int("max-bytes", 60<<10, "maximum bytes of paths per response")
	depth := c.Int("max-depth", 3, "maximum listing depth")
	root, err := c.open(args, "list_directory", "List root-relative paths in depth-first order. Directories end in / and symlinks in @. Continue with the indicated offset.")
	if err != nil {
		return err
	}
	defer root.Close()
	if *size < 1 || *size > maxBytes {
		return fmt.Errorf("--max-bytes must be between 1 and %d", maxBytes)
	}
	if *depth < 1 {
		return errors.New("--max-depth must be positive")
	}

	if c.action == "describe" {
		c.desc += " Regular files include tab-separated size in bytes and modification time in UTC."
		return json.NewEncoder(out).Encode(map[string]any{
			"name": c.name, "description": c.desc,
			"parameters": map[string]any{
				"type": "object", "additionalProperties": false,
				"properties": map[string]any{
					"path":    map[string]any{"type": "string", "description": "Relative directory path (default .)"},
					"depth":   map[string]any{"type": "integer", "minimum": 1, "maximum": *depth, "description": "Levels to list (default 1)"},
					"offset":  map[string]any{"type": "integer", "minimum": 1, "description": "First entry after filtering (1-based, default 1)"},
					"limit":   map[string]any{"type": "integer", "minimum": 1, "description": "Maximum entries to return"},
					"exclude": map[string]any{"type": "array", "items": map[string]string{"type": "string"}, "description": "Case-sensitive Go path.Match globs for base names at every level. Matching directories are skipped."},
				},
			},
		})
	}
	req := &listRequest{Path: ".", Depth: 1, Offset: 1, Limit: math.MaxInt}
	if err := decode(in, &req); err != nil {
		return err
	}
	if req == nil {
		return errors.New("expected one JSON object")
	}
	if req.Depth < 1 || req.Depth > *depth || req.Offset < 1 || req.Limit < 1 {
		return fmt.Errorf("expected depth 1..%d and positive offset and limit", *depth)
	}
	for _, pattern := range req.Exclude {
		if _, err := path.Match(pattern, ""); err != nil {
			return fmt.Errorf("invalid exclude pattern %q: %w", pattern, err)
		}
	}
	start, err := directory(root, req.Path)
	if err != nil {
		return err
	}
	if *observe {
		*size = min(*size, (64<<10)-256)
	}
	p := listPage{req: req, budget: *size}
	if err := p.walk(root.FS(), start, req.Depth); err != nil && err != fs.SkipAll {
		return err
	}
	if *observe {
		req.Path = start
		key, _ := json.Marshal(req)
		fmt.Fprintf(out, observationHeader+"directory:%x\n", sha256.Sum256(key))
	}
	_, err = p.buf.WriteTo(out)
	return err
}

type listPage struct {
	req                   *listRequest
	budget, seen, written int
	buf                   bytes.Buffer
}

func (p *listPage) walk(tree fs.FS, dir string, depth int) error {
	entries, err := fs.ReadDir(tree, dir) // Sorted by name.
	if err != nil {
		return err
	}
next:
	for _, entry := range entries {
		for _, pattern := range p.req.Exclude {
			if match, _ := path.Match(pattern, entry.Name()); match {
				continue next
			}
		}
		name := path.Join(dir, entry.Name())
		link := entry.Type()&fs.ModeSymlink != 0
		p.seen++
		if p.seen >= p.req.Offset {
			line := name
			if link {
				line += "@"
			} else if entry.IsDir() {
				line += "/"
			} else if entry.Type().IsRegular() {
				info, err := entry.Info()
				if err != nil {
					return err
				}
				line += fmt.Sprintf("\t%d\t%s", info.Size(), info.ModTime().UTC().Format(time.RFC3339Nano))
			}
			if p.written == p.req.Limit || p.buf.Len()+len(line)+1 > p.budget {
				if p.written == 0 {
					return fmt.Errorf("entry %d exceeds --max-bytes; skip with offset %d", p.seen, p.seen+1)
				}
				fmt.Fprintf(&p.buf, "[More entries available. Next offset: %d]\n", p.seen)
				return fs.SkipAll
			}
			p.buf.WriteString(line)
			p.buf.WriteByte('\n')
			p.written++
		}
		if depth > 1 && !link && entry.IsDir() {
			if err := p.walk(tree, name, depth-1); err != nil {
				return err
			}
		}
	}
	return nil
}
