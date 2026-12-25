// Command read_file exposes line-numbered UTF-8 text to shakushi.
package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"unicode/utf8"
)

const (
	defaultBytes = 60 << 10
	// Leave space for the continuation message in shakushi's 64 KiB output.
	maxBytes           = (64 << 10) - 128
	defaultDescription = "Read numbered lines from a UTF-8 text file relative to the configured root. Use the next offset to continue."
)

type request struct {
	Path   string `json:"path"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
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
	flags := flag.NewFlagSet("read_file", flag.ContinueOnError)
	observe := flags.Bool("observe", false, "emit a shakushi observation key")
	dir := flags.String("root", "", "required directory for relative paths")
	name := flags.String("name", "read_file", "tool name")
	desc := flags.String("description", defaultDescription, "tool description")
	size := flags.Int("max-bytes", defaultBytes, "maximum bytes of numbered text per response")
	if err := flags.Parse(args); err != nil {
		return err
	}
	sub := flags.Arg(0)
	if *dir == "" || flags.NArg() != 1 || (sub != "describe" && sub != "call") {
		return errors.New("usage: read_file --root DIR [options] describe|call")
	}
	if *size < 1 || *size > maxBytes {
		return fmt.Errorf("--max-bytes must be between 1 and %d", maxBytes)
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
		return json.NewEncoder(out).Encode(map[string]any{
			"name": *name, "description": *desc,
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
	req := request{Offset: 1, Limit: int(^uint(0) >> 1)}
	dec := json.NewDecoder(in)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("expected one JSON object")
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
		fmt.Fprintf(out, "@17beac95-1546-4a08-9497-d4aac0f14db1-Shakushi-Observation-Key: file:%x\n", sha256.Sum256(key))
	}
	return read(root, req, *size, out)
}

func read(root *os.Root, req request, budget int, out io.Writer) error {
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
