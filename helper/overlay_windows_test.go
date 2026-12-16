package helper

import (
	"image"
	"testing"
)

// The arrow's tip marks the spot, at any scale and point of the pulse, and
// nothing is cut off at the window's edges.
func TestMarkerTip(t *testing.T) {
	loadFont()
	for _, s := range []float64{1, 1.5, 2} {
		m := &marker{name: "Ana", color: [3]uint8{20, 184, 166}, scale: s, w: int32(110 * s), h: int32(72 * s)}
		for _, at := range []float64{0, 0.5} {
			img := renderMarker(m, at)
			if a := img.RGBAAt(int(m.w)/2, int(tipY(s))).A; a < 200 {
				t.Errorf("scale %v, t %v: alpha %d at the tip", s, at, a)
			}
			b := img.Bounds()
			for _, edge := range []image.Rectangle{
				{Min: b.Min, Max: image.Pt(b.Max.X, 1)}, {Min: image.Pt(0, b.Max.Y-1), Max: b.Max},
				{Min: b.Min, Max: image.Pt(1, b.Max.Y)}, {Min: image.Pt(b.Max.X-1, 0), Max: b.Max},
			} {
				for y := edge.Min.Y; y < edge.Max.Y; y++ {
					for x := edge.Min.X; x < edge.Max.X; x++ {
						if img.RGBAAt(x, y).A != 0 {
							t.Fatalf("scale %v, t %v: drawing touches the edge at %d,%d", s, at, x, y)
						}
					}
				}
			}
		}
	}
}
