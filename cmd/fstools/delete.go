package main

import (
	"encoding/json"
	"fmt"
	"io"
)

func (c *command) runDelete(args []string, in io.Reader, out io.Writer) error {
	root, err := c.open(args, "delete_file", "Delete a regular file by its root-relative path.")
	if err != nil {
		return err
	}
	defer root.Close()
	if c.action == "describe" {
		return json.NewEncoder(out).Encode(map[string]any{
			"name": c.name, "description": c.desc + " Permanent deletion without confirmation or trash.",
			"parameters": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"path"},
				"properties": map[string]any{"path": map[string]any{"type": "string", "minLength": 1}}},
		})
	}
	var req struct {
		Path string `json:"path"`
	}
	if err := decode(in, &req); err != nil {
		return err
	}
	name, _, err := regular(root, req.Path, false)
	if err != nil {
		return err
	}
	if err := root.Remove(name); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "Deleted %s\n", name)
	return err
}
