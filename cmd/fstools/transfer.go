package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func (c *command) transfer(op string, args []string, in io.Reader, out io.Writer) error {
	overwrite := c.Bool("overwrite", false, "allow replacing an existing regular file")
	desc := "Copy a regular file, including binary data."
	if op == "move" {
		desc = "Move or rename a regular file on the same filesystem."
	}
	root, err := c.open(args, op+"_file", desc)
	if err != nil {
		return err
	}
	defer root.Close()
	if c.action == "describe" {
		policy := " Destination must not exist."
		if *overwrite {
			policy = " Existing destination files will be overwritten."
		}
		return json.NewEncoder(out).Encode(map[string]any{
			"name": c.name, "description": c.desc + " Use root-relative paths. Destination parent must exist." + policy,
			"parameters": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"source", "destination"},
				"properties": map[string]any{
					"source":      map[string]any{"type": "string", "minLength": 1},
					"destination": map[string]any{"type": "string", "minLength": 1, "description": "Full relative file path, including the new file name."},
				}},
		})
	}
	var req struct {
		Source      string `json:"source"`
		Destination string `json:"destination"`
	}
	if err := decode(in, &req); err != nil {
		return err
	}
	src, info, err := regular(root, req.Source, false)
	if err != nil {
		return err
	}
	dst, existing, err := regular(root, req.Destination, true)
	if err != nil {
		return err
	}
	if existing != nil {
		if os.SameFile(info, existing) {
			return errors.New("source and destination identify the same file")
		}
		if !*overwrite {
			return errors.New("destination already exists")
		}
	}
	if op == "copy" {
		err = copyFile(root, src, dst, info, existing != nil)
	} else {
		err = moveFile(root, src, dst, existing != nil)
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "%s: %s -> %s\n", op, src, dst)
	return err
}

// Only the last component of a destination may be absent.
func regular(root *os.Root, raw string, allowMissing bool) (string, os.FileInfo, error) {
	if !filepath.IsLocal(raw) || strings.ContainsRune(raw, 0) || os.IsPathSeparator(raw[len(raw)-1]) || filepath.Base(raw) == "." || filepath.Base(raw) == ".." {
		return "", nil, errors.New("expected a local relative file path")
	}
	for _, part := range strings.Split(filepath.ToSlash(raw), "/") {
		if part == ".." {
			return "", nil, errors.New("parent traversal is not allowed")
		}
	}
	name := filepath.Clean(raw)
	if _, err := directory(root, filepath.Dir(name)); err != nil {
		return "", nil, err
	}
	info, err := root.Lstat(name)
	if allowMissing && errors.Is(err, os.ErrNotExist) {
		return name, nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	if !info.Mode().IsRegular() {
		return "", nil, fmt.Errorf("%s is not a regular file", name)
	}
	return name, info, nil
}
