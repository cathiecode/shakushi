// Command write_file writes UTF-8 text directly under a configured root.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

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
	flags := flag.NewFlagSet("write_file", flag.ContinueOnError)
	dir := flags.String("root", "", "required root directory")
	name := flags.String("name", "write_file", "tool name")
	desc := flags.String("description", "Write UTF-8 text to a relative path, creating missing parent directories.", "tool description")
	size := flags.Int64("max-bytes", 1<<20, "maximum UTF-8 content size in bytes")
	overwrite := flags.Bool("overwrite", false, "allow replacing existing file contents")
	if err := flags.Parse(args); err != nil {
		return err
	}
	sub := flags.Arg(0)
	if *dir == "" || flags.NArg() != 1 || (sub != "describe" && sub != "call") {
		return errors.New("usage: write_file --root DIR [options] describe|call")
	}
	if *size < 1 {
		return errors.New("--max-bytes must be positive")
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
		policy := "Only new files may be created."
		if *overwrite {
			policy = "Existing files will be overwritten."
		}
		return json.NewEncoder(out).Encode(map[string]any{
			"name": *name, "description": fmt.Sprintf("%s %s Maximum %d bytes.", *desc, policy, *size),
			"parameters": map[string]any{
				"type": "object", "required": []string{"path", "content"}, "additionalProperties": false,
				"properties": map[string]any{
					"path":    map[string]string{"type": "string", "description": "Relative file path"},
					"content": map[string]string{"type": "string", "description": "Entire file contents, including any final newline"},
				},
			},
		})
	}
	// Allow JSON escapes (up to six bytes per content byte) and room for the path.
	const overhead = 64 << 10
	if *size > (1<<63-1-overhead-1)/6 {
		return errors.New("--max-bytes too large")
	}
	bound := 6*(*size) + overhead
	data, err := io.ReadAll(io.LimitReader(in, bound+1))
	if err != nil {
		return err
	}
	if int64(len(data)) > bound {
		return errors.New("request too large")
	}
	if !utf8.Valid(data) {
		return errors.New("expected UTF-8 JSON")
	}
	var req struct {
		Path    string  `json:"path"`
		Content *string `json:"content"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("expected one JSON object")
	}
	if req.Content == nil {
		return errors.New("content is required")
	}
	if int64(len(*req.Content)) > *size {
		return fmt.Errorf("content exceeds %d bytes", *size)
	}
	path := req.Path
	if !filepath.IsLocal(path) || strings.ContainsRune(path, 0) || filepath.Base(path) == "." || filepath.Base(path) == ".." || os.IsPathSeparator(path[len(path)-1]) {
		return errors.New("expected a local relative file path")
	}
	if err := write(root, path, *req.Content, *overwrite); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "Wrote %d bytes to %s\n", len(*req.Content), path)
	return err
}

func write(root *os.Root, path, content string, overwrite bool) error {
	if err := root.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	// Exclusive creation keeps the default no-overwrite policy atomic.
	f, err := root.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if errors.Is(err, os.ErrExist) && overwrite {
		info, err := root.Lstat(path)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("can only overwrite regular files")
		}
		f, err = root.OpenFile(path, os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		// Check the opened file before truncating it.
		actual, err := f.Stat()
		if err != nil || !os.SameFile(info, actual) {
			f.Close()
			if err != nil {
				return err
			}
			return errors.New("file changed before overwrite")
		}
		if err := f.Truncate(0); err != nil {
			f.Close()
			return err
		}
	} else if err != nil {
		return err
	}
	_, err = f.WriteString(content)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}
