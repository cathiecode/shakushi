// Command edit_file applies one checked line edit to an existing text file.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

type request struct {
	Path string    `json:"path"`
	Line int       `json:"line"`
	Old  []*string `json:"old"`
	New  []*string `json:"new"`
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
	flags := flag.NewFlagSet("edit_file", flag.ContinueOnError)
	dir := flags.String("root", "", "required root directory")
	name := flags.String("name", "edit_file", "tool name")
	desc := flags.String("description", "Edit an existing UTF-8 file at a 1-based line. Supply whole lines without line numbers or newline characters.", "tool description")
	size := flags.Int64("max-bytes", 1<<20, "maximum file bytes before and after editing")
	if err := flags.Parse(args); err != nil {
		return err
	}
	sub := flags.Arg(0)
	if *dir == "" || flags.NArg() != 1 || (sub != "describe" && sub != "call") {
		return errors.New("usage: edit_file --root DIR [options] describe|call")
	}
	if *size < 1 || *size > (math.MaxInt64-65536)/12 {
		return errors.New("invalid --max-bytes")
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
		lines := func(help string) any {
			return map[string]any{"type": "array", "items": map[string]string{"type": "string"}, "description": help}
		}
		return json.NewEncoder(out).Encode(map[string]any{
			"name": *name, "description": *desc,
			"parameters": map[string]any{
				"type": "object", "required": []string{"path", "line", "old", "new"}, "additionalProperties": false,
				"properties": map[string]any{
					"path": map[string]string{"type": "string", "description": "Relative file path"},
					"line": map[string]any{"type": "integer", "minimum": 1, "description": "First line (1-based). Use last line + 1 to append, 1 for an empty file."},
					"old":  lines("Exact original lines including whitespace. [] inserts before line without checking content."),
					"new":  lines("Replacement lines. [] deletes the original lines."),
				},
			},
		})
	}
	var req request
	bound := 12*(*size) + 65536
	data, err := io.ReadAll(io.LimitReader(in, bound))
	if err != nil {
		return err
	}
	if int64(len(data)) == bound {
		return errors.New("request too large")
	}
	if !utf8.Valid(data) {
		return errors.New("expected UTF-8 JSON")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("expected one JSON object")
	}
	if !filepath.IsLocal(req.Path) || req.Line < 1 || req.Old == nil || req.New == nil {
		return errors.New("expected relative path, positive line and both old and new arrays")
	}
	for _, group := range [][]*string{req.Old, req.New} {
		for _, line := range group {
			if line == nil || strings.ContainsAny(*line, "\r\n\x00") {
				return errors.New("each element must be one string without CR, LF or NUL")
			}
		}
	}
	if err := edit(root, req, *size); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "Edited %s at line %d: %d lines removed, %d inserted\n", req.Path, req.Line, len(req.Old), len(req.New))
	return err
}

func edit(root *os.Root, req request, size int64) (err error) {
	info, err := root.Lstat(req.Path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("expected a regular file")
	}
	f, err := root.OpenFile(req.Path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	actual, err := f.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, actual) {
		return errors.New("file changed before opening")
	}
	data, err := io.ReadAll(io.LimitReader(f, size+1))
	if err != nil {
		return err
	}
	if int64(len(data)) > size {
		return errors.New("file exceeds --max-bytes")
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return errors.New("expected UTF-8 text without NUL")
	}
	result, err := splice(string(data), req)
	if err != nil {
		return err
	}
	if int64(len(result)) > size {
		return errors.New("edited file exceeds --max-bytes")
	}
	if result == string(data) {
		return errors.New("edit makes no change")
	}
	if _, err := f.WriteAt([]byte(result), 0); err != nil {
		return err
	}
	if err := f.Truncate(int64(len(result))); err != nil {
		return err
	}
	return nil
}

// Keep untouched lines byte-for-byte, including their line endings.
func splice(text string, req request) (string, error) {
	body := strings.TrimPrefix(text, "\ufeff")
	bom := text[:len(text)-len(body)]
	lines := strings.SplitAfter(body, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	start := req.Line - 1
	if start > len(lines) || len(req.Old) > len(lines)-start {
		return "", errors.New("line range outside file; read the file again")
	}
	end := start + len(req.Old)
	for i, want := range req.Old {
		got := strings.TrimSuffix(strings.TrimSuffix(lines[start+i], "\n"), "\r")
		if got != *want {
			return "", fmt.Errorf("content mismatch at line %d; read the file again", req.Line+i)
		}
	}
	eol := "\n"
	if first, _, ok := strings.Cut(body, "\n"); ok && strings.HasSuffix(first, "\r") {
		eol = "\r\n"
	}
	var b strings.Builder
	b.WriteString(bom)
	for _, s := range lines[:start] {
		b.WriteString(s)
	}
	if start > 0 && start == len(lines) && len(req.New) > 0 && !strings.HasSuffix(body, "\n") {
		b.WriteString(eol)
	}
	for i, s := range req.New {
		b.WriteString(*s)
		if i+1 < len(req.New) || end < len(lines) || strings.HasSuffix(body, "\n") || *s == "" {
			b.WriteString(eol)
		}
	}
	for _, s := range lines[end:] {
		b.WriteString(s)
	}
	return b.String(), nil
}
