package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"unicode/utf8"
)

const (
	defaultBytes = 60 << 10
	// Leave space for the continuation message in shakushi's 64 KiB output.
	maxBytes           = (64 << 10) - 128
	defaultDescription = "Read numbered lines from a UTF-8 text file relative to the configured root. Use the next offset to continue."
)

type readRequest struct {
	Path   string `json:"path"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
}

func (c *command) runRead(args []string, in io.Reader, out io.Writer) error {
	observe := c.Bool("observe", false, "emit a shakushi observation key")

	size := c.Int("max-bytes", defaultBytes, "maximum bytes of numbered text per response")
	root, err := c.open(args, "read_file", defaultDescription)
	if err != nil {
		return err
	}
	defer root.Close()
	if *size < 1 || *size > maxBytes {
		return fmt.Errorf("--max-bytes must be between 1 and %d", maxBytes)
	}

	if c.action == "describe" {
		return json.NewEncoder(out).Encode(map[string]any{
			"name": c.name, "description": c.desc,
			"parameters": map[string]any{
				"type": "object", "required": []string{"path"}, "additionalProperties": false,
				"properties": map[string]any{
					"path":   map[string]any{"type": "string", "description": "Relative file path"},
					"offset": map[string]any{"type": "integer", "minimum": 1, "description": "First line to read (1-based, default 1)"},
					"limit":  map[string]any{"type": "integer", "minimum": 1, "description": "Maximum lines to return"},
				},
			},
		})
	}
	req := readRequest{Offset: 1, Limit: int(^uint(0) >> 1)}
	if err := decode(in, &req); err != nil {
		return err
	}

	if !filepath.IsLocal(req.Path) || req.Offset < 1 || req.Limit < 1 {
		return errors.New("expected a local relative path and positive offset and limit")
	}
	if *observe {
		// Reserve room for both the observation header and continuation line.
		*size = min(*size, (64<<10)-256)
		scope := req
		scope.Path = filepath.ToSlash(filepath.Clean(req.Path))
		key, _ := json.Marshal(scope)
		fmt.Fprintf(out, observationHeader+"file:%x\n", sha256.Sum256(key))
	}
	return read(root, req, *size, out)
}

func read(root *os.Root, req readRequest, budget int, out io.Writer) error {
	// Check before opening to avoid blocking on a named pipe.
	info, err := root.Stat(req.Path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("expected a regular file")
	}
	f, err := root.Open(req.Path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err = f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("expected a regular file")
	}

	reader := bufio.NewReaderSize(f, 64<<10)
	var page bytes.Buffer
	for n := 1; ; n++ {
		if n >= req.Offset && n-req.Offset >= req.Limit {
			if _, err := reader.Peek(1); err == io.EOF {
				break
			} else if err != nil {
				return err
			}
			fmt.Fprintf(&page, "[More lines available. Next offset: %d]\n", n)
			break
		}
		line, err := reader.ReadSlice('\n')
		for n < req.Offset && err == bufio.ErrBufferFull {
			line, err = reader.ReadSlice('\n')
		}
		if err == bufio.ErrBufferFull && page.Len() > 0 {
			fmt.Fprintf(&page, "[More lines available. Next offset: %d]\n", n)
			break
		}
		if err == bufio.ErrBufferFull {
			return fmt.Errorf("line %d too long; skip with offset %d", n, n+1)
		}
		if err != nil && err != io.EOF {
			return err
		}
		if len(line) == 0 {
			break
		}
		if n < req.Offset {
			continue
		}
		if !utf8.Valid(line) || bytes.IndexByte(line, 0) >= 0 {
			return errors.New("expected UTF-8 text without NUL bytes")
		}
		if n == 1 {
			line = bytes.TrimPrefix(line, []byte("\xef\xbb\xbf"))
		}
		line = bytes.TrimSuffix(bytes.TrimSuffix(line, []byte("\n")), []byte("\r"))
		prefix := fmt.Sprintf("%d: ", n)
		if page.Len()+len(prefix)+len(line)+1 > budget {
			if page.Len() == 0 {
				return fmt.Errorf("line %d exceeds --max-bytes; skip with offset %d", n, n+1)
			}
			fmt.Fprintf(&page, "[More lines available. Next offset: %d]\n", n)
			break
		}
		page.WriteString(prefix)
		page.Write(line)
		page.WriteByte('\n')
	}
	_, err = page.WriteTo(out)
	return err
}
