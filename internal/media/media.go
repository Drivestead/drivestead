// Package media validates and sanitises uploaded files.
//
// Images (JPEG, PNG, WebP, HEIC) are identified by magic bytes, decoded,
// auto-rotated from the EXIF orientation, downscaled if very large and
// re-encoded. Re-encoding drops every byte of metadata (EXIF, GPS, XMP, ICC,
// maker notes) and any payload smuggled after the image data. PDFs can't be
// re-encoded, so they are stored as-is and only ever served as downloads.
package media

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"

	"github.com/gen2brain/heic"
	"golang.org/x/image/webp"
)

// Stored MIME types.
const (
	MimeJPEG = "image/jpeg"
	MimePNG  = "image/png"
	MimePDF  = "application/pdf"
)

// Limits.
const (
	MaxPixels = 60_000_000 // ~ 60 MP; bounds decode memory (decompression bombs)
	MaxSide   = 16_000
	// MaxDecodedBytes bounds the memory of one decoded image. The pixel limit
	// alone isn't enough: a 16-bit PNG needs 8 bytes per pixel, so 60 MP would
	// be ~480 MB, and the container runs with a 512 MB limit.
	MaxDecodedBytes = 192 << 20
	StoreMaxDim     = 2560 // long edge of the stored image
	ThumbMaxDim     = 480
	jpegQuality     = 85
)

// ErrUnsupported is returned for file types that aren't allowed.
var ErrUnsupported = errors.New("unsupported file type: use JPEG, PNG, WebP, HEIC or PDF")

// Kind is the detected input type.
type Kind string

const (
	KindJPEG Kind = "jpeg"
	KindPNG  Kind = "png"
	KindWebP Kind = "webp"
	KindHEIC Kind = "heic"
	KindPDF  Kind = "pdf"
)

// Sniff identifies a file by its magic bytes. The client-supplied content
// type and file name are never trusted.
func Sniff(b []byte) (Kind, bool) {
	switch {
	case len(b) >= 3 && b[0] == 0xFF && b[1] == 0xD8 && b[2] == 0xFF:
		return KindJPEG, true
	case len(b) >= 8 && bytes.Equal(b[:8], []byte("\x89PNG\r\n\x1a\n")):
		return KindPNG, true
	case len(b) >= 12 && bytes.Equal(b[:4], []byte("RIFF")) && bytes.Equal(b[8:12], []byte("WEBP")):
		return KindWebP, true
	case len(b) >= 12 && bytes.Equal(b[4:8], []byte("ftyp")):
		switch string(b[8:12]) {
		case "heic", "heix", "hevc", "hevx", "heim", "heis", "mif1", "msf1":
			return KindHEIC, true
		}
	case len(b) >= 5 && bytes.Equal(b[:5], []byte("%PDF-")):
		return KindPDF, true
	}
	return "", false
}

// Result is a sanitised file ready to store.
type Result struct {
	Data   []byte
	Mime   string
	Width  int
	Height int
	Thumb  []byte // JPEG thumbnail; nil for PDFs
}

// sem serialises image decoding. One decode can use up to MaxDecodedBytes,
// so several in parallel could exhaust the container's memory.
var sem = make(chan struct{}, 1)

// Process validates and sanitises raw upload bytes. Image work runs one at
// a time; ctx cancels the wait for a turn.
func Process(ctx context.Context, raw []byte) (*Result, error) {
	kind, ok := Sniff(raw)
	if !ok {
		return nil, ErrUnsupported
	}
	if kind == KindPDF {
		if err := checkPDF(raw); err != nil {
			return nil, err
		}
		return &Result{Data: raw, Mime: MimePDF}, nil
	}

	cfg, err := decodeConfig(kind, raw)
	if err != nil {
		return nil, errors.New("could not read image: file is corrupt or not the type it claims to be")
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > MaxSide || cfg.Height > MaxSide ||
		cfg.Width*cfg.Height > MaxPixels || int64(cfg.Width)*int64(cfg.Height)*bytesPerPixel(cfg.ColorModel) > MaxDecodedBytes {
		return nil, errors.New("image dimensions are too large")
	}
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	img, err := decode(kind, raw)
	if err != nil {
		return nil, errors.New("could not decode image")
	}
	// Downscale first, then rotate: rotation is a per-pixel copy.
	stored := fit(img, StoreMaxDim)
	if kind == KindJPEG {
		stored = applyOrientation(stored, jpegOrientation(raw))
	}
	res := &Result{Width: stored.Bounds().Dx(), Height: stored.Bounds().Dy()}
	var buf bytes.Buffer
	if kind == KindPNG && hasAlpha(stored) {
		enc := png.Encoder{CompressionLevel: png.BestCompression}
		if err := enc.Encode(&buf, stored); err != nil {
			return nil, err
		}
		res.Mime = MimePNG
	} else {
		if err := jpeg.Encode(&buf, flatten(stored), &jpeg.Options{Quality: jpegQuality}); err != nil {
			return nil, err
		}
		res.Mime = MimeJPEG
	}
	res.Data = buf.Bytes()

	var tb bytes.Buffer
	if err := jpeg.Encode(&tb, flatten(fit(stored, ThumbMaxDim)), &jpeg.Options{Quality: 80}); err != nil {
		return nil, err
	}
	res.Thumb = tb.Bytes()
	return res, nil
}

// bytesPerPixel is the in-memory size of one decoded pixel, rounded up.
func bytesPerPixel(m color.Model) int64 {
	switch m {
	case color.RGBA64Model, color.NRGBA64Model:
		return 8
	case color.GrayModel, color.AlphaModel:
		return 1
	case color.Gray16Model, color.Alpha16Model:
		return 2
	case color.YCbCrModel, color.NYCbCrAModel:
		return 3 // 4:4:4 worst case (4:2:0 needs 1.5)
	}
	return 4
}

func decodeConfig(k Kind, b []byte) (image.Config, error) {
	r := bytes.NewReader(b)
	switch k {
	case KindJPEG:
		return jpeg.DecodeConfig(r)
	case KindPNG:
		return png.DecodeConfig(r)
	case KindWebP:
		return webp.DecodeConfig(r)
	case KindHEIC:
		return heic.DecodeConfig(r)
	}
	return image.Config{}, ErrUnsupported
}

func decode(k Kind, b []byte) (image.Image, error) {
	r := bytes.NewReader(b)
	switch k {
	case KindJPEG:
		return jpeg.Decode(r)
	case KindPNG:
		return png.Decode(r)
	case KindWebP:
		return webp.Decode(r)
	case KindHEIC:
		return heic.Decode(r)
	}
	return nil, ErrUnsupported
}

// checkPDF does a basic structural check. It does not make the PDF safe to
// render: PDFs are served only as attachments with a sandbox CSP.
func checkPDF(b []byte) error {
	tail := b
	if len(tail) > 2048 {
		tail = tail[len(tail)-2048:]
	}
	if !bytes.Contains(tail, []byte("%%EOF")) {
		return errors.New("PDF appears to be truncated or corrupt")
	}
	return nil
}

// fit shrinks img so its long edge is at most maxDim. It averages k x k
// blocks of pixels for an integer factor k (a box filter), which is exact
// area averaging and needs memory only for the output and one row. Kernel
// resamplers such as CatmullRom keep a float buffer of dst-width x
// src-height x 32 bytes, about 250 MB for an ordinary 12 MP photo.
func fit(img image.Image, maxDim int) image.Image {
	b := img.Bounds()
	long := max(b.Dx(), b.Dy())
	if long <= maxDim {
		return img
	}
	k := (long + maxDim - 1) / maxDim
	return boxReduce(img, k)
}

// boxReduce averages k x k blocks. Up to k-1 edge rows/columns that don't
// fill a whole block are dropped (less than one output pixel).
func boxReduce(src image.Image, k int) *image.RGBA {
	b := src.Bounds()
	dw, dh := max(1, b.Dx()/k), max(1, b.Dy()/k)
	cols := min(dw*k, b.Dx())
	rows := min(k, b.Dy())
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	row := image.NewRGBA(image.Rect(0, 0, cols, 1))
	acc := make([]uint32, dw*4) // per channel at most k*k*255; k <= 7 here
	for dy := 0; dy < dh; dy++ {
		clear(acc)
		n := uint32(0)
		for j := 0; j < rows; j++ {
			y := b.Min.Y + dy*k + j
			if y >= b.Max.Y {
				break
			}
			// draw.Draw has fast paths from YCbCr, NRGBA, RGBA and Gray
			// into RGBA, and produces premultiplied values to average.
			draw.Draw(row, row.Bounds(), src, image.Pt(b.Min.X, y), draw.Src)
			p := row.Pix
			for x := 0; x < cols; x++ {
				d := (x / k) * 4
				s := x * 4
				acc[d] += uint32(p[s])
				acc[d+1] += uint32(p[s+1])
				acc[d+2] += uint32(p[s+2])
				acc[d+3] += uint32(p[s+3])
			}
			n += uint32(min(k, cols)) // #nosec G115 -- k <= 7 (16000 px / 2560), cols > 0
		}
		o := dst.PixOffset(0, dy)
		for i, v := range acc {
			dst.Pix[o+i] = uint8((v + n/2) / n) // #nosec G115 -- mean of uint8 samples, <= 255
		}
	}
	return dst
}

func hasAlpha(img image.Image) bool {
	if o, ok := img.(interface{ Opaque() bool }); ok {
		return !o.Opaque()
	}
	return true
}

// flatten composites onto white so transparent areas don't turn black in JPEG.
func flatten(img image.Image) image.Image {
	if !hasAlpha(img) {
		return img
	}
	b := img.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
	draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Over)
	return dst
}
