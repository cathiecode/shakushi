package main

import (
	"bytes"
	"encoding/json"
	"testing"
)

func invokeTool(op string, args []string) []string {
	return append(append([]string{}, args[:len(args)-1]...), op, args[len(args)-1])
}

func TestOperations(t *testing.T) {
	root := t.TempDir()
	for op, name := range map[string]string{"read": "read_file", "write": "write_file", "list": "list_directory", "edit": "edit_file", "search": "search_file", "view": "view_image"} {
		var buf bytes.Buffer
		if err := run([]string{"--root", root, op, "describe"}, nil, &buf); err != nil {
			t.Fatal(err)
		}
		var tool struct {
			Name       string
			Parameters struct{ Properties map[string]any }
		}
		if err := json.Unmarshal(buf.Bytes(), &tool); err != nil || tool.Name != name || tool.Parameters.Properties["path"] == nil {
			t.Fatal(buf.String(), err)
		}
	}
	for _, args := range [][]string{{"read"}, {"--overwrite", "read", "describe"}, {"--observe", "write", "describe"}, {"read", "write", "call"}, {"unknown", "describe"}} {
		if run(append([]string{"--root", root}, args...), nil, &bytes.Buffer{}) == nil {
			t.Error(args)
		}
	}
}
