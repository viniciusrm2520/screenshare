package tray

import (
	"image"
	"math"

	"github.com/fogleman/gg"
)

// Menu icons: the page's line icons (24-unit grid, 2-unit round stroke), in
// the accent colour, which reads on light and dark menus. "Modo Servidor" has
// none: its place in the menu is the check mark's.

func lineIcon(draw func(dc *gg.Context)) image.Image {
	const s = 32
	dc := gg.NewContext(s, s)
	dc.Scale(s/24.0, s/24.0)
	dc.SetHexColor("#0d9488")
	dc.SetLineWidth(2.4 * s / 24)
	dc.SetLineCapRound()
	dc.SetLineJoinRound()
	draw(dc)
	dc.Stroke()
	return dc.Image()
}

func lines(dc *gg.Context, pts ...float64) {
	dc.NewSubPath()
	for i := 0; i+1 < len(pts); i += 2 {
		dc.LineTo(pts[i], pts[i+1])
	}
}

func screenIcon() []byte {
	return encodeIcon(lineIcon(func(dc *gg.Context) {
		lines(dc, 3, 4, 21, 4, 21, 16, 3, 16)
		dc.ClosePath()
		lines(dc, 8, 20, 16, 20)
		lines(dc, 12, 16, 12, 20)
	}), 32)
}

func linkIcon() []byte {
	return encodeIcon(lineIcon(func(dc *gg.Context) {
		// Two open links of a chain, along the diagonal, joined in the middle.
		dc.RotateAbout(-math.Pi/4, 12, 12)
		dc.NewSubPath()
		dc.LineTo(10, 7.5)
		dc.DrawArc(6, 12, 4.5, -math.Pi/2, -3*math.Pi/2)
		dc.LineTo(10, 16.5)
		dc.NewSubPath()
		dc.LineTo(14, 7.5)
		dc.DrawArc(18, 12, 4.5, -math.Pi/2, math.Pi/2)
		dc.LineTo(14, 16.5)
		lines(dc, 8.5, 12, 15.5, 12)
	}), 32)
}

func exitIcon() []byte {
	return encodeIcon(lineIcon(func(dc *gg.Context) {
		lines(dc, 14, 4, 20, 4, 20, 20, 14, 20)
		lines(dc, 15, 12, 4, 12)
		lines(dc, 8, 8, 4, 12, 8, 16)
	}), 32)
}
