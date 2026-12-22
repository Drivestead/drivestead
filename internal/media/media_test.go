package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"testing"
)

// pngHeader returns a PNG whose IHDR claims w x h at the given bit depth.
// DecodeConfig only reads IHDR, so the size check must reject it before
// any pixel memory is allocated.
func pngHeader(t *testing.T, w, h uint32, sixteenBit bool) []byte {
	t.Helper()
	var img image.Image = image.NewNRGBA(image.Rect(0, 0, 1, 1))
	if sixteenBit {
		img = image.NewNRGBA64(image.Rect(0, 0, 1, 1))
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	b := buf.Bytes()
	// signature(8) + length(4) + "IHDR"(4) + data(13) + crc(4)
	binary.BigEndian.PutUint32(b[16:], w)
	binary.BigEndian.PutUint32(b[20:], h)
	binary.BigEndian.PutUint32(b[29:], crc32.ChecksumIEEE(b[12:29]))
	return b
}

func TestDecodedMemoryBudget(t *testing.T) {
	ctx := context.Background()
	// 16-bit, 30 MP: under MaxPixels but ~240 MB decoded.
	if _, err := Process(ctx, pngHeader(t, 6000, 5000, true)); err == nil || err.Error() != "image dimensions are too large" {
		t.Fatalf("16-bit 30 MP PNG: got %v, want size rejection", err)
	}
	// 8-bit, 60 MP+: over MaxPixels.
	if _, err := Process(ctx, pngHeader(t, 8000, 8000, false)); err == nil || err.Error() != "image dimensions are too large" {
		t.Fatalf("8-bit 64 MP PNG: got %v, want size rejection", err)
	}
}

func TestBoxReduceAverages(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 4, 2))
	// Left 2x2 block: black and white -> mid grey. Right block: solid red.
	src.Set(0, 0, color.Black)
	src.Set(1, 0, color.White)
	src.Set(0, 1, color.White)
	src.Set(1, 1, color.Black)
	for x := 2; x < 4; x++ {
		for y := 0; y < 2; y++ {
			src.Set(x, y, color.RGBA{255, 0, 0, 255})
		}
	}
	got := boxReduce(src, 2)
	if got.Bounds().Dx() != 2 || got.Bounds().Dy() != 1 {
		t.Fatalf("size %v", got.Bounds())
	}
	if c := got.RGBAAt(0, 0); c.R != 128 || c.G != 128 || c.B != 128 || c.A != 255 {
		t.Errorf("grey block = %v", c)
	}
	if c := got.RGBAAt(1, 0); c != (color.RGBA{255, 0, 0, 255}) {
		t.Errorf("red block = %v", c)
	}
}

func TestProcessDownscalesAndStripsTypeConfusion(t *testing.T) {
	ctx := context.Background()
	img := image.NewRGBA(image.Rect(0, 0, 3000, 1000))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	res, err := Process(ctx, buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if res.Width > StoreMaxDim || res.Height > StoreMaxDim || res.Width != 1500 {
		t.Errorf("stored %dx%d, want long edge <= %d (1500 for k=2)", res.Width, res.Height, StoreMaxDim)
	}
	if res.Thumb == nil {
		t.Error("no thumbnail")
	}
	for _, bad := range [][]byte{
		[]byte("<html><script>alert(1)</script>"),
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
	} {
		if _, err := Process(ctx, bad); err != ErrUnsupported {
			t.Errorf("%q: got %v, want ErrUnsupported", bad[:10], err)
		}
	}
}

func TestProcessHonoursCancelledContext(t *testing.T) {
	sem <- struct{}{} // another decode is running
	defer func() { <-sem }()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var buf bytes.Buffer
	_ = png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 10, 10)))
	if _, err := Process(ctx, buf.Bytes()); err != context.Canceled {
		t.Fatalf("got %v, want context.Canceled", err)
	}
}
