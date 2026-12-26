// Command fstools exposes one fixed filesystem operation per shakushi tool.
package main

import (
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
)

const usage = "usage: fstools --root DIR [options] read|write|edit|list|search|view|copy|move|delete describe|call"
const observationHeader = "@17beac95-1546-4a08-9497-d4aac0f14db1-Shakushi-Observation-Key: "

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type command struct {
	*flag.FlagSet
	dir, name, desc, action string
}

func run(args []string, in io.Reader, out io.Writer) error {
	if len(args) < 2 {
		return errors.New(usage)
	}
	op, action := args[len(args)-2], args[len(args)-1]
	if action != "describe" && action != "call" {
		return errors.New(usage)
	}
	c := command{FlagSet: flag.NewFlagSet("fstools "+op, flag.ContinueOnError), action: action}
	args = args[:len(args)-2]
	switch op {
	case "read":
		return c.runRead(args, in, out)
	case "write":
		return c.runWrite(args, in, out)
	case "edit":
		return c.runEdit(args, in, out)
	case "list":
		return c.runList(args, in, out)
	case "search":
		return c.runSearch(args, in, out)
	case "view":
		return c.runView(args, in, out)
	case "copy", "move":
		return c.transfer(op, args, in, out)
	case "delete":
		return c.runDelete(args, in, out)
	default:
		return errors.New(usage)
	}
}

func (c *command) open(args []string, name, desc string) (*os.Root, error) {
	c.StringVar(&c.dir, "root", "", "required root directory")
	c.StringVar(&c.name, "name", name, "tool name")
	c.StringVar(&c.desc, "description", desc, "tool description")
	if err := c.Parse(args); err != nil {
		return nil, err
	}
	if c.dir == "" || c.NArg() != 0 {
		return nil, errors.New(usage)
	}
	if !regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`).MatchString(c.name) {
		return nil, errors.New("invalid tool name")
	}
	return os.OpenRoot(c.dir)
}

func decode(in io.Reader, dst any) error {
	dec := json.NewDecoder(in)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("expected one JSON object")
	}
	return nil
}

// Reject symlinks even when the caller explicitly names a directory below one.
func directory(root *os.Root, dir string) (string, error) {
	if !filepath.IsLocal(dir) {
		return "", errors.New("expected a local relative directory")
	}
	start := filepath.ToSlash(filepath.Clean(dir))
	current := "."
	for _, part := range strings.Split(start, "/") {
		current = path.Join(current, part)
		info, err := root.Lstat(current)
		if err != nil {
			return "", err
		}
		if !info.IsDir() || info.Mode()&fs.ModeSymlink != 0 {
			return "", fmt.Errorf("%s is not a directory or is a symlink", current)
		}
	}
	return start, nil
}
