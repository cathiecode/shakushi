package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestViewImage(t *testing.T) {
	dir := t.TempDir()
	args := []string{"--root", dir, "--max-dimension", "40"}
	var out bytes.Buffer
	if err := run(append(args, "--name", "photo", "--description", "test", "view", "describe"), strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	var spec struct{ Name, Description string }
	if json.Unmarshal(out.Bytes(), &spec) != nil || spec.Name != "photo" || spec.Description != "test" {
		t.Fatal(out.String())
	}
	src := image.NewNRGBA(image.Rect(0, 0, 20, 80))
	for _, format := range []string{"png", "jpeg", "gif"} {
		var b bytes.Buffer
		var err error
		switch format {
		case "png":
			err = png.Encode(&b, src)
		case "jpeg":
			err = jpeg.Encode(&b, src, nil)
		case "gif":
			err = gif.Encode(&b, src, nil)
		}
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(dir, "photo"), b.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		out.Reset()
		if err = run(append(args, "view", "call"), strings.NewReader(`{"path":"photo"}`), &out); err != nil {
			t.Fatal(err)
		}
		text, payload, ok := strings.Cut(out.String(), header)
		if !ok || !strings.Contains(text, "original: 20x80\nimage: 10x40") {
			t.Fatal("unexpected output")
		}
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(payload))
		if err != nil {
			t.Fatal(err)
		}
		img, err := jpeg.Decode(bytes.NewReader(raw))
		if err != nil || img.Bounds().Size() != image.Pt(10, 40) {
			t.Fatal("bad JPEG")
		}
		if r, _, _, _ := img.At(0, 0).RGBA(); format == "png" && r < 65000 {
			t.Fatal("missing white background")
		}
	}
	for _, input := range []string{`{"path":"../outside"}`, `{"path":"."}`, `{"path":"photo","extra":1}`, `{"path":"photo"} {}`} {
		out.Reset()
		if err := run(append(args, "view", "call"), strings.NewReader(input), &out); err == nil || out.Len() != 0 {
			t.Fatal(input)
		}
	}
}

func TestBudget(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 256, 128))
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range src.Pix {
		src.Pix[i] = byte(rng.Uint32())
	}
	for i := 3; i < len(src.Pix); i += 4 {
		src.Pix[i] = 255
	}
	data, size, err := encode(src, 1536, 2500)
	if err != nil || size.X >= 256 || base64.StdEncoding.EncodedLen(len(data)) > 2500 {
		t.Fatal(size, err)
	}
	if _, size, err = encode(src, 1536, 1<<20); err != nil || size != src.Bounds().Size() {
		t.Fatal(size, err)
	}
	if _, _, err = encode(src, 1536, 4); err == nil {
		t.Fatal("impossible budget accepted")
	}
}
