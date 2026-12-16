package mcpserver

import (
	"image"
	"image/color"
	"testing"
)

func solid(w, h int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{R: uint8(y * 255 / h), A: 255})
		}
	}
	return img
}

// TestCut checks that tall screenshots come in parts and every part fits the edge.
func TestCut(t *testing.T) {
	cases := []struct {
		w, h, parts int
	}{
		{800, 600, 1},    // fits as it is
		{1440, 3000, 2},  // a tall page in two parts
		{1440, 20000, 4}, // very tall: at most four parts, scaled down
		{3200, 1000, 1},  // wide: scaled down
	}
	for _, c := range cases {
		parts := cut(solid(c.w, c.h), RegionIn{Width: 1, Height: 1}, true)
		if len(parts) != c.parts {
			t.Errorf("%dx%d: %d parts, want %d", c.w, c.h, len(parts), c.parts)
		}
		var sum float64
		for _, p := range parts {
			b := p.img.Bounds()
			if b.Dx() > maxEdge || b.Dy() > maxEdge {
				t.Errorf("%dx%d: part %v larger than %d", c.w, c.h, b, maxEdge)
			}
			sum += p.region.Height
		}
		if sum < 0.999 || sum > 1.001 {
			t.Errorf("%dx%d: parts cover %.4f of the height", c.w, c.h, sum)
		}
	}
	// A region zooms in: the bottom-right quarter of a 2000x2000 image, at full resolution.
	parts := cut(solid(2000, 2000), RegionIn{X: 0.5, Y: 0.5, Width: 0.5, Height: 0.5}, true)
	if len(parts) != 1 || parts[0].img.Bounds().Dx() != 1000 || parts[0].region.X != 0.5 {
		t.Errorf("region: %+v", parts)
	}
	if _, err := checkRegion(&RegionIn{X: 0.8, Width: 0.5, Height: 1}); err == nil {
		t.Error("region past the edge accepted")
	}
}
