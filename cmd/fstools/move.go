package main

import (
	"errors"
	"os"
)

func moveFile(root *os.Root, src, dst string, replace bool) error {
	if replace {
		return root.Rename(src, dst)
	}
	// Root.Rename can replace a file. Reserve the absent name exclusively so
	// concurrent creators cannot silently lose their file between Lstat and Rename.
	reservation, err := root.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	info, err := reservation.Stat()
	if closeErr := reservation.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		current, e := root.Lstat(dst)
		if e != nil || !os.SameFile(info, current) || current.Size() != 0 {
			return errors.New("destination changed before move")
		}
		err = root.Rename(src, dst)
	}
	if err != nil {
		removeCreated(root, dst, info)
	}
	return err
}
