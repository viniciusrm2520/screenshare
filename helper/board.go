package helper

import (
	"image"
	"math"

	"github.com/fogleman/gg"
)

// The whiteboard: strokes viewers draw on the shared screen, kept until
// cleared. boardCanvas is the picture; the OS layer puts it on the monitor.

const (
	boardMaxStrokes = 600
	boardMaxPoints  = 2000 // per stroke
	boardMaxBatch   = 256  // numbers (x, y, x, y...) in one message
	// Line width as a fraction of the screen's height. The page uses the
	// same one, so its strokes cover those in the video.
	boardLine = 0.006
)

type strokeKey struct{ owner, stroke int }

type boardStroke struct {
	key   strokeKey
	color [3]uint8
	pts   []float64
}

type boardCanvas struct {
	dc      *gg.Context
	w, h    float64
	strokes []*boardStroke
	dirty   image.Rectangle // changed since the last present
}

func newBoardCanvas(w, h int) *boardCanvas {
	return &boardCanvas{dc: gg.NewContext(w, h), w: float64(w), h: float64(h)}
}

func (b *boardCanvas) image() *image.RGBA { return b.dc.Image().(*image.RGBA) }

// add appends points (fractions of the screen) to a stroke, starting it if new.
func (b *boardCanvas) add(key strokeKey, color [3]uint8, pts []float64) {
	var s *boardStroke
	for i := len(b.strokes) - 1; i >= 0 && s == nil; i-- {
		if b.strokes[i].key == key {
			s = b.strokes[i]
		}
	}
	if s == nil {
		if len(b.strokes) >= boardMaxStrokes {
			return
		}
		s = &boardStroke{key: key, color: color}
		b.strokes = append(b.strokes, s)
	}
	if len(s.pts)+len(pts) > 2*boardMaxPoints {
		return
	}
	// Only the new part is painted, joined to the last point.
	from := max(len(s.pts)-2, 0)
	s.pts = append(s.pts, pts...)
	b.paint(s, from)
}

// clear removes the strokes of one person, or everyone's when owner < 0, and
// reports whether any are left.
func (b *boardCanvas) clear(owner int) bool {
	kept := b.strokes[:0]
	for _, s := range b.strokes {
		if owner >= 0 && s.key.owner != owner {
			kept = append(kept, s)
		}
	}
	b.strokes = kept
	img := b.image()
	clear(img.Pix)
	for _, s := range b.strokes {
		b.paint(s, 0)
	}
	b.dirty = img.Bounds()
	return len(b.strokes) > 0
}

func (b *boardCanvas) paint(s *boardStroke, from int) {
	pts := s.pts[from:]
	if len(pts) < 2 {
		return
	}
	lw := math.Max(2, b.h*boardLine)
	b.dc.SetRGB255(int(s.color[0]), int(s.color[1]), int(s.color[2]))
	minX, minY, maxX, maxY := b.w, b.h, 0.0, 0.0
	for i := 0; i+1 < len(pts); i += 2 {
		x, y := pts[i]*b.w, pts[i+1]*b.h
		minX, maxX = math.Min(minX, x), math.Max(maxX, x)
		minY, maxY = math.Min(minY, y), math.Max(maxY, y)
		if len(pts) > 2 {
			b.dc.LineTo(x, y)
		}
	}
	if len(pts) == 2 {
		b.dc.DrawCircle(pts[0]*b.w, pts[1]*b.h, lw/2)
		b.dc.Fill()
	} else {
		b.dc.SetLineWidth(lw)
		b.dc.SetLineCapRound()
		b.dc.SetLineJoinRound()
		b.dc.Stroke()
	}
	pad := lw + 2
	r := image.Rect(int(minX-pad), int(minY-pad), int(math.Ceil(maxX+pad)), int(math.Ceil(maxY+pad)))
	b.dirty = b.dirty.Union(r.Intersect(b.image().Bounds()))
}

// boardPoints checks the points of a "draw" message.
func boardPoints(v any) []float64 {
	list, _ := v.([]any)
	if len(list) < 2 || len(list)%2 != 0 || len(list) > boardMaxBatch {
		return nil
	}
	out := make([]float64, len(list))
	for i, p := range list {
		f, ok := p.(float64)
		if !ok || !(f >= 0 && f <= 1) {
			return nil
		}
		out[i] = f
	}
	return out
}
