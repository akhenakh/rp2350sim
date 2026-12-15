// pngcheck asserts basic properties of a rendered PNG: dimensions, a minimum
// number of distinct colours and optional non-black content on a row. Used by
// tools/smoke.sh so a blank or wrongly-sized snapshot fails the build without
// storing fragile goldens.
package main

import (
	"flag"
	"fmt"
	"image"
	_ "image/png"
	"os"
)

func main() {
	wantW := flag.Int("w", 0, "expected width (0 to skip)")
	wantH := flag.Int("h", 0, "expected height (0 to skip)")
	minColors := flag.Int("colors", 2, "minimum number of distinct colours")
	nonblackRow := flag.Int("nonblack-row", -1, "require at least one non-black pixel on this row")
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: pngcheck [-w N] [-h N] [-colors N] [-nonblack-row N] file.png")
		os.Exit(2)
	}
	f, err := os.Open(flag.Arg(0))
	if err != nil {
		fmt.Fprintln(os.Stderr, "pngcheck:", err)
		os.Exit(1)
	}
	defer func() { _ = f.Close() }()
	img, _, err := image.Decode(f)
	if err != nil {
		fmt.Fprintln(os.Stderr, "pngcheck:", err)
		os.Exit(1)
	}
	b := img.Bounds()
	if *wantW != 0 && b.Dx() != *wantW {
		fmt.Fprintf(os.Stderr, "pngcheck: width %d, want %d\n", b.Dx(), *wantW)
		os.Exit(1)
	}
	if *wantH != 0 && b.Dy() != *wantH {
		fmt.Fprintf(os.Stderr, "pngcheck: height %d, want %d\n", b.Dy(), *wantH)
		os.Exit(1)
	}
	seen := map[uint32]struct{}{}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bb, a := img.At(x, y).RGBA()
			seen[r>>8<<24|g>>8<<16|bb>>8<<8|a>>8] = struct{}{}
		}
	}
	if len(seen) < *minColors {
		fmt.Fprintf(os.Stderr, "pngcheck: %d colours, want at least %d\n", len(seen), *minColors)
		os.Exit(1)
	}
	if *nonblackRow >= 0 {
		y := *nonblackRow
		if y < b.Min.Y || y >= b.Max.Y {
			fmt.Fprintf(os.Stderr, "pngcheck: row %d outside image height %d\n", y, b.Dy())
			os.Exit(1)
		}
		found := false
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bb, a := img.At(x, y).RGBA()
			if a != 0 && (r != 0 || g != 0 || bb != 0) {
				found = true
				break
			}
		}
		if !found {
			fmt.Fprintf(os.Stderr, "pngcheck: row %d is entirely black\n", y)
			os.Exit(1)
		}
	}
	fmt.Printf("pngcheck: %dx%d, %d colours\n", b.Dx(), b.Dy(), len(seen))
}
