package main

import (
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
)

func copyFile(root *os.Root, src, dst string, info os.FileInfo, replace bool) error {
	in, err := root.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	actual, err := in.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(actual, info) {
		return errors.New("source changed before copy")
	}

	// Replace an existing destination by name so its other hard links are untouched.
	name := dst
	if replace {
		name = filepath.Join(filepath.Dir(dst), ".fstools-"+rand.Text())
	}
	out, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	created, err := out.Stat()
	if err == nil {
		_, err = io.Copy(out, in)
	}
	if err == nil {
		err = out.Chmod(actual.Mode().Perm())
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err == nil && replace {
		err = root.Rename(name, dst)
	}
	if err != nil {
		removeCreated(root, name, created)
	}
	return err
}

func removeCreated(root *os.Root, name string, created os.FileInfo) {
	if current, err := root.Lstat(name); err == nil && created != nil && os.SameFile(current, created) {
		root.Remove(name)
	}
}
