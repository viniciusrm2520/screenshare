package helper

import "testing"

func TestBoardCanvas(t *testing.T) {
	b := newBoardCanvas(200, 100)
	red, blue := [3]uint8{255, 0, 0}, [3]uint8{0, 0, 255}
	b.add(strokeKey{1, 1}, red, []float64{0.1, 0.5})
	b.add(strokeKey{1, 1}, red, []float64{0.4, 0.5}) // joined to the first batch
	b.add(strokeKey{2, 1}, blue, []float64{0.6, 0.5, 0.9, 0.5})
	if c := b.image().RGBAAt(50, 50); c.R < 200 || c.A < 200 {
		t.Errorf("batches of a stroke aren't joined: %v", c)
	}
	if b.dirty.Empty() || b.dirty.Dy() > 20 {
		t.Errorf("dirty %v should hug the lines", b.dirty)
	}
	if !b.clear(1) {
		t.Error("the other person's stroke is gone")
	}
	if c := b.image().RGBAAt(50, 50); c.A != 0 {
		t.Errorf("cleared stroke still there: %v", c)
	}
	if c := b.image().RGBAAt(150, 50); c.B < 200 {
		t.Errorf("kept stroke missing: %v", c)
	}
	if b.clear(-1) || b.image().RGBAAt(150, 50).A != 0 {
		t.Error("clear all left something")
	}
}

func TestBoardPoints(t *testing.T) {
	if got := boardPoints([]any{0.1, 0.2, 1.0, 0.0}); len(got) != 4 {
		t.Errorf("valid points refused: %v", got)
	}
	for _, bad := range []any{nil, []any{}, []any{0.1}, []any{0.1, 1.2}, []any{0.1, "x"}, make([]any, boardMaxBatch+2)} {
		if got := boardPoints(bad); got != nil {
			t.Errorf("accepted %v", bad)
		}
	}
}
