package main

import "golang.org/x/sys/windows"

// liner disables processed input during Prompt and restores the mode it
// inherited afterwards. Make Ctrl+C an interrupt between prompts even if
// the parent shell left it configured as a buffered keystroke.
func prepareREPL() (func(), error) {
	in := windows.Stdin
	var mode uint32
	if err := windows.GetConsoleMode(in, &mode); err != nil {
		return nil, err
	}
	if err := windows.SetConsoleMode(in, mode|windows.ENABLE_PROCESSED_INPUT); err != nil {
		return nil, err
	}
	return func() { _ = windows.SetConsoleMode(in, mode) }, nil
}
