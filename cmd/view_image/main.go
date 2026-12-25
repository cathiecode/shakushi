// Command view_image returns a bounded JPEG attachment to shakushi.
package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"

	"golang.org/x/image/draw"
)

const (
	header    = "@17beac95-1546-4a08-9497-d4aac0f14db1-Shakushi-Attachment: data:image/jpeg;base64,"
	maxFile   = 32 << 20
	maxPixels = 40_000_000
)

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string, in io.Reader, out io.Writer) error {
	flags := flag.NewFlagSet("view_image", flag.ContinueOnError)
	dir := flags.String("root", "", "required directory for relative paths")
	name := flags.String("name", "view_image", "tool name")
	desc := flags.String("description", "View a JPEG, PNG or GIF (first frame) relative to the configured root. Returns a potentially resized JPEG.", "tool description")
	dimension := flags.Int("max-dimension", 1536, "maximum output width or height in pixels")
	budget := flags.Int("max-bytes", 1<<20, "maximum Base64 payload bytes")
	if err := flags.Parse(args); err != nil {
		return err
	}
	sub := flags.Arg(0)
	if *dir == "" || flags.NArg() != 1 || (sub != "describe" && sub != "call") {
		return errors.New("usage: view_image --root DIR [options] describe|call")
	}
	if *dimension < 1 || *dimension > 65535 {
		return errors.New("--max-dimension must be between 1 and 65535")
	}
	if *budget < 1 {
		return errors.New("--max-bytes must be positive")
	}
	if !regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`).MatchString(*name) {
		return errors.New("invalid tool name")
	}
	root, err := os.OpenRoot(*dir)
	if err != nil {
		return err
	}
	defer root.Close()
	if sub == "describe" {
		return json.NewEncoder(out).Encode(map[string]any{
			"name": *name, "description": *desc,
			"parameters": map[string]any{"type": "object", "required": []string{"path"}, "additionalProperties": false,
				"properties": map[string]any{"path": map[string]string{"type": "string", "description": "Relative file path"}}},
		})
	}
	var req struct {
		Path string `json:"path"`
	}
	dec := json.NewDecoder(in)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF || !filepath.IsLocal(req.Path) {
		return errors.New("expected one JSON object with a local relative path")
	}
	src, err := readImage(root, req.Path)
	if err != nil {
		return err
	}
	data, size, err := encode(src, *dimension, *budget)
	if err != nil {
		return err
	}
	original := src.Bounds().Size()
	_, err = fmt.Fprintf(out, "path: %q\noriginal: %dx%d\nimage: %dx%d\n%s%s\n", req.Path, original.X, original.Y, size.X, size.Y, header, base64.StdEncoding.EncodeToString(data))
	return err
}

func readImage(root *os.Root, path string) (image.Image, error) {
	info, err := root.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("expected a regular file")
	}
	f, err := root.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err = f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxFile {
		return nil, errors.New("expected a regular file up to 32 MiB")
	}
	// Inspect and decode the same bytes even if the file changes during the call.
	data, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxFile {
		return nil, errors.New("image exceeds 32 MiB")
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxPixels/cfg.Height {
		return nil, errors.New("invalid dimensions or image exceeds 40 megapixels")
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	return src, err
}

func encode(src image.Image, dimension, budget int) ([]byte, image.Point, error) {
	s := src.Bounds().Size()
	long := max(s.X, s.Y)
	var buf bytes.Buffer
	for side := min(long, dimension); side > 0; side = side * 3 / 4 {
		scale := float64(side) / float64(long)
		size := image.Pt(max(1, int(math.Round(float64(s.X)*scale))), max(1, int(math.Round(float64(s.Y)*scale))))
		dst := image.NewRGBA(image.Rectangle{Max: size})
		draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
		draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
		for _, quality := range []int{85, 70, 55} {
			buf.Reset()
			if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: quality}); err != nil {
				return nil, image.Point{}, err
			}
			if base64.StdEncoding.EncodedLen(buf.Len()) <= budget {
				return buf.Bytes(), size, nil
			}
		}
	}
	return nil, image.Point{}, errors.New("JPEG cannot fit within --max-bytes")
}
