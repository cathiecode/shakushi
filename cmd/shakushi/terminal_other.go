//go:build !windows

package main

func prepareREPL() (func(), error) { return func() {}, nil }
