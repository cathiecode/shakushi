package main

import (
	"bytes"
	"math"
)

const attachmentHeader = "@17beac95-1546-4a08-9497-d4aac0f14db1-Shakushi-Attachment:"

// Separate attachment lines before applying the ordinary 64 KiB text cap.
// Keep draining even a rejected line, so its tail cannot become prompt text.
type execOutput struct {
	capped
	remaining     int
	sawAttachment bool
	images        []string
	problem       string
	line          bytes.Buffer
	overflow      bool
}

func (w *execOutput) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		chunk, rest, complete := bytes.Cut(p, []byte{'\n'})
		p = rest
		// Buffer only enough for the text cap or one attachment plus framing.
		const framing = len(attachmentHeader) + len(jpegPrefix) + 2
		room := min(max(limit, w.remaining), math.MaxInt-framing) + framing - w.line.Len()
		if len(chunk) > room {
			w.overflow = true
			chunk = chunk[:room]
		}
		w.line.Write(chunk)
		if complete {
			w.finishLine(true)
		}
	}
	return n, nil
}

func (w *execOutput) finishLine(newline bool) {
	defer w.line.Reset()
	overflow := w.overflow
	w.overflow = false
	value, ok := bytes.CutPrefix(w.line.Bytes(), []byte(attachmentHeader))
	if !ok {
		w.capped.Write(w.line.Bytes())
		if newline {
			w.capped.Write([]byte{'\n'})
		}
		return
	}
	w.sawAttachment = true
	if w.problem != "" {
		return
	}
	value = bytes.TrimSuffix(value, []byte{'\r'})
	value = bytes.TrimPrefix(value, []byte(" "))
	if overflow {
		w.problem = "attachment byte limit exceeded"
		return
	}
	url := string(value)
	if err := consumeJPEG(url, &w.remaining); err != nil {
		w.problem = err.Error()
		return
	}
	w.images = append(w.images, url)
}
