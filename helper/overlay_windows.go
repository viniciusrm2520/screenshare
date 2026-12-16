//go:build windows

package helper

import (
	"image"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"github.com/fogleman/gg"
	"github.com/golang/freetype/truetype"
	"golang.org/x/image/font"
)

// Overlay draws viewers' pointers and the remote-control banner on the
// streamer's real screen. Each one is a small layered window: topmost,
// click-through, never activated, and left out of screen captures where
// Windows supports it. One dedicated OS thread owns them all.
type Overlay struct {
	thread uint32
	mu     sync.Mutex
	queue  []func()
}

const (
	markerLife    = 3 * time.Second
	frameMS       = 33
	maxMarkers    = 12
	wmOverlayWake = wmApp + 1
)

type marker struct {
	hwnd   uintptr
	born   time.Time
	name   string
	color  [3]uint8
	scale  float64
	origin point
	w, h   int32
}

var (
	wndProcCB = func() uintptr {
		return newCallback(func(hwnd, msg, wp, lp uintptr) uintptr {
			r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
			return r
		})
	}()
	className = utf16("ScreenShareOverlay")
)

// StartOverlay starts the overlay thread; nil if it couldn't be set up.
func StartOverlay() *Overlay {
	o := &Overlay{}
	ready := make(chan bool)
	go o.run(ready)
	if !<-ready {
		return nil
	}
	return o
}

func (o *Overlay) post(f func()) {
	o.mu.Lock()
	o.queue = append(o.queue, f)
	o.mu.Unlock()
	procPostThreadMessageW.Call(uintptr(o.thread), wmOverlayWake, 0, 0)
}

// Ping shows a marker at (x, y), fractions of monitor `mon`.
func (o *Overlay) Ping(mon rect, scale float64, x, y float64, name string, color [3]uint8) {
	o.post(func() { o.addMarker(mon, scale, x, y, name, color) })
}

// Banner shows (text != "") or removes the control banner on `mon`.
func (o *Overlay) Banner(mon rect, scale float64, text string) {
	o.post(func() { o.setBanner(mon, scale, text) })
}

var (
	markers []*marker
	banner  uintptr
	timerID uintptr
	faces   = map[int]font.Face{}
	ttf     *truetype.Font
)

func (o *Overlay) run(ready chan bool) {
	runtime.LockOSThread()
	var m msg
	procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, pmNoRemove)
	o.thread = currentThreadID()
	wc := wndClassEx{WndProc: wndProcCB, Instance: moduleHandle(), ClassName: className}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if r, _, _ := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		ready <- false
		return
	}
	loadFont()
	ready <- true

	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		switch {
		case m.Message == wmOverlayWake:
			o.mu.Lock()
			q := o.queue
			o.queue = nil
			o.mu.Unlock()
			for _, f := range q {
				f()
			}
			if len(markers) > 0 && timerID == 0 {
				timerID, _, _ = procSetTimer.Call(0, 0, frameMS, 0)
			}
		case m.Message == wmTimer && m.Hwnd == 0:
			kept := markers[:0]
			for _, mk := range markers {
				if time.Since(mk.born) >= markerLife {
					procDestroyWindow.Call(mk.hwnd)
					continue
				}
				kept = append(kept, mk)
			}
			markers = kept
			for _, mk := range markers {
				drawMarker(mk)
			}
			if len(markers) == 0 && timerID != 0 {
				procKillTimer.Call(0, timerID)
				timerID = 0
			}
		default:
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
	}
}

func loadFont() {
	dir := os.Getenv("WINDIR")
	if dir == "" {
		dir = `C:\Windows`
	}
	for _, f := range []string{"segoeuib.ttf", "segoeui.ttf", "arialbd.ttf", "arial.ttf"} {
		b, err := os.ReadFile(filepath.Join(dir, "Fonts", f))
		if err != nil {
			continue
		}
		if t, err := truetype.Parse(b); err == nil {
			ttf = t
			return
		}
	}
}

func face(px float64) font.Face {
	if ttf == nil {
		return nil
	}
	k := int(math.Round(px * 4))
	if f, ok := faces[k]; ok {
		return f
	}
	f := truetype.NewFace(ttf, &truetype.Options{Size: px, Hinting: font.HintingFull})
	faces[k] = f
	return f
}

func createLayered(x, y, w, h int32) uintptr {
	hwnd, _, _ := procCreateWindowExW.Call(
		wsExLayered|wsExTransparent|wsExTopmost|wsExToolWindow|wsExNoActivate,
		uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(utf16(""))),
		wsPopup, uintptr(x), uintptr(y), uintptr(w), uintptr(h), 0, 0, moduleHandle(), 0)
	return hwnd
}

func show(hwnd uintptr) {
	// Visible to the streamer, left out of the capture (Windows 10 2004+).
	procSetWindowDisplayAffinity.Call(hwnd, wdaExcludeCapture)
	procShowWindow.Call(hwnd, swShowNoActivate)
}

// The pointer icon, the one on the page's "Apontar" button: corners in its
// 24-unit grid, tip first. The tip marks the spot.
var pointerIcon = [][2]float64{{5, 3}, {11, 20}, {13.5, 12.5}, {21, 10}}

const (
	pointerSize = 34.0 // px at scale 1
	labelShift  = 11.0 // the name is centred under the arrow, not its tip
)

func tipY(s float64) float64 { return 12 * s }

func (o *Overlay) addMarker(mon rect, s, x, y float64, name string, color [3]uint8) {
	if len(markers) >= maxMarkers {
		procDestroyWindow.Call(markers[0].hwnd)
		markers = markers[1:]
	}
	labelW := 0.0
	if f := face(15 * s); f != nil {
		dc := gg.NewContext(1, 1)
		dc.SetFontFace(f)
		labelW, _ = dc.MeasureString(name)
	}
	w := int32(math.Ceil(math.Max(labelW+(24+2*labelShift)*s, 110*s)))
	h := int32(math.Ceil(72 * s))
	px := float64(mon.Left) + clamp01(x)*float64(mon.w())
	py := float64(mon.Top) + clamp01(y)*float64(mon.h())
	origin := point{int32(px - float64(w)/2), int32(py - tipY(s))}
	hwnd := createLayered(origin.X, origin.Y, w, h)
	if hwnd == 0 {
		return
	}
	mk := &marker{hwnd: hwnd, born: time.Now(), name: name, color: color, scale: s, origin: origin, w: w, h: h}
	drawMarker(mk)
	show(hwnd)
	markers = append(markers, mk)
}

func drawMarker(m *marker) {
	present(m.hwnd, m.origin, m.w, m.h, renderMarker(m, time.Since(m.born).Seconds()))
}

// renderMarker draws the marker t seconds into its life.
func renderMarker(m *marker, t float64) *image.RGBA {
	dc := gg.NewContext(int(m.w), int(m.h))
	life := markerLife.Seconds()
	fade := 1.0
	if t > life-0.6 {
		fade = clamp01((life - t) / 0.6)
	}
	s := m.scale
	cx, cy := float64(m.w)/2, tipY(s)
	r, g, b := float64(m.color[0])/255, float64(m.color[1])/255, float64(m.color[2])/255
	// Dark halo, then the arrow in the viewer's colour, pulsing from the tip.
	pulse := math.Sin(math.Pi * t)
	u := pointerSize / 24 * s * (1 + 0.15*pulse*pulse)
	for _, p := range pointerIcon {
		dc.LineTo(cx+(p[0]-pointerIcon[0][0])*u, cy+(p[1]-pointerIcon[0][1])*u)
	}
	dc.ClosePath()
	dc.SetLineCapRound()
	dc.SetLineJoinRound()
	dc.SetRGBA(0, 0, 0, 0.55*fade)
	dc.SetLineWidth(4.5 * u)
	dc.StrokePreserve()
	dc.SetRGBA(r, g, b, 0.35*fade)
	dc.FillPreserve()
	dc.SetRGBA(r, g, b, fade)
	dc.SetLineWidth(2 * u)
	dc.Stroke()
	if f := face(15 * s); f != nil {
		dc.SetFontFace(f)
		tw, _ := dc.MeasureString(m.name)
		lw, lh := tw+16*s, 22*s
		lx, ly := cx+labelShift*s, cy+32*s
		dc.SetRGBA(r, g, b, fade)
		dc.DrawRoundedRectangle(lx-lw/2, ly, lw, lh, 6*s)
		dc.Fill()
		dc.SetRGBA(10.0/255, 11.0/255, 14.0/255, fade)
		dc.DrawStringAnchored(m.name, lx, ly+lh/2, 0.5, 0.35)
	}
	return dc.Image().(*image.RGBA)
}

func (o *Overlay) setBanner(mon rect, s float64, text string) {
	if banner != 0 {
		procDestroyWindow.Call(banner)
		banner = 0
	}
	f := face(15 * s)
	if text == "" || f == nil {
		return
	}
	dc := gg.NewContext(1, 1)
	dc.SetFontFace(f)
	tw, _ := dc.MeasureString(text)
	w := int32(math.Min(math.Ceil(tw+32*s), float64(mon.w())))
	h := int32(math.Ceil(32 * s))
	origin := point{mon.Left + (mon.w()-w)/2, mon.Top + int32(6*s)}
	hwnd := createLayered(origin.X, origin.Y, w, h)
	if hwnd == 0 {
		return
	}
	dc = gg.NewContext(int(w), int(h))
	dc.SetFontFace(f)
	dc.SetRGBA255(200, 40, 40, 235)
	dc.DrawRoundedRectangle(0, 0, float64(w), float64(h), 8*s)
	dc.Fill()
	dc.SetRGB(1, 1, 1)
	dc.DrawStringAnchored(text, float64(w)/2, float64(h)/2, 0.5, 0.35)
	present(hwnd, origin, w, h, dc.Image().(*image.RGBA))
	show(hwnd)
	banner = hwnd
}

// present hands a premultiplied RGBA image to a layered window.
func present(hwnd uintptr, origin point, w, h int32, img *image.RGBA) {
	screen, _, _ := procGetDC.Call(0)
	mem, _, _ := procCreateCompatibleDC.Call(screen)
	var bi bitmapInfo
	bi.Header = bitmapInfoHeader{Width: w, Height: -h, Planes: 1, BitCount: 32, Compression: biRGB}
	bi.Header.Size = uint32(unsafe.Sizeof(bi.Header))
	var bits unsafe.Pointer
	bmp, _, _ := procCreateDIBSection.Call(screen, uintptr(unsafe.Pointer(&bi)), dibRGBColors, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp != 0 && bits != nil {
		dst := unsafe.Slice((*byte)(bits), int(w*h*4))
		src := img.Pix
		for i := 0; i+3 < len(dst) && i+3 < len(src); i += 4 {
			dst[i], dst[i+1], dst[i+2], dst[i+3] = src[i+2], src[i+1], src[i], src[i+3]
		}
		old, _, _ := procSelectObject.Call(mem, bmp)
		sz := size{w, h}
		src0 := point{}
		blend := blendFunction{0, 0, 255, 1}
		procUpdateLayeredWindow.Call(hwnd, screen, uintptr(unsafe.Pointer(&origin)), uintptr(unsafe.Pointer(&sz)), mem,
			uintptr(unsafe.Pointer(&src0)), 0, uintptr(unsafe.Pointer(&blend)), ulwAlpha)
		procSelectObject.Call(mem, old)
		procDeleteObject.Call(bmp)
	}
	procDeleteDC.Call(mem)
	procReleaseDC.Call(0, screen)
}

func clamp01(v float64) float64 { return math.Max(0, math.Min(1, v)) }

// ThumbW x ThumbH is the grayscale thumbnail a page may send to tell
// monitors of the same shape apart.
const (
	ThumbW = 32
	ThumbH = 18
)

func monitorThumb(r rect) []byte {
	screen, _, _ := procGetDC.Call(0)
	if screen == 0 {
		return nil
	}
	defer procReleaseDC.Call(0, screen)
	mem, _, _ := procCreateCompatibleDC.Call(screen)
	bmp, _, _ := procCreateCompatibleBitmap.Call(screen, ThumbW, ThumbH)
	defer func() {
		if bmp != 0 {
			procDeleteObject.Call(bmp)
		}
		if mem != 0 {
			procDeleteDC.Call(mem)
		}
	}()
	if mem == 0 || bmp == 0 {
		return nil
	}
	old, _, _ := procSelectObject.Call(mem, bmp)
	procSetStretchBltMode.Call(mem, halftone)
	ok, _, _ := procStretchBlt.Call(mem, 0, 0, ThumbW, ThumbH, screen, uintptr(r.Left), uintptr(r.Top), uintptr(r.w()), uintptr(r.h()), srccopy)
	procSelectObject.Call(mem, old)
	if ok == 0 {
		return nil
	}
	var bi bitmapInfo
	bi.Header = bitmapInfoHeader{Width: ThumbW, Height: -ThumbH, Planes: 1, BitCount: 32, Compression: biRGB}
	bi.Header.Size = uint32(unsafe.Sizeof(bi.Header))
	buf := make([]byte, ThumbW*ThumbH*4)
	if n, _, _ := procGetDIBits.Call(mem, bmp, 0, ThumbH, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&bi)), dibRGBColors); n == 0 {
		return nil
	}
	out := make([]byte, ThumbW*ThumbH)
	for i := range out {
		p := buf[i*4:]
		out[i] = byte((uint32(p[2])*299 + uint32(p[1])*587 + uint32(p[0])*114) / 1000)
	}
	return out
}

// thumbDistance ignores an overall brightness shift between capture and
// screen: mean-centred sum of absolute differences.
func thumbDistance(a, b []byte) int64 {
	mean := func(v []byte) int64 {
		var s int64
		for _, x := range v {
			s += int64(x)
		}
		return s / int64(max(len(v), 1))
	}
	ma, mb := mean(a), mean(b)
	var d int64
	for i := range a {
		x := (int64(a[i]) - ma) - (int64(b[i]) - mb)
		if x < 0 {
			x = -x
		}
		d += x
	}
	return d
}

// PickMonitor finds the monitor a shared picture shows: monitors of the
// picture's shape, then the thumbnail to choose between them, then primary.
func PickMonitor(aspect float64, thumb []byte) (rect, float64, bool) {
	list := monitors()
	if len(list) == 0 {
		return rect{}, 1, false
	}
	var cand []monitor
	for _, m := range list {
		shape := float64(m.r.w()) / math.Max(1, float64(m.r.h()))
		if aspect > 0 && math.Abs(shape-aspect) < 0.03 {
			cand = append(cand, m)
		}
	}
	if len(cand) == 0 && thumb != nil {
		cand = list
	}
	if len(cand) > 1 && thumb != nil {
		best, bestD := -1, int64(math.MaxInt64)
		for i, m := range cand {
			if t := monitorThumb(m.r); t != nil {
				if d := thumbDistance(thumb, t); d < bestD {
					best, bestD = i, d
				}
			}
		}
		if best >= 0 {
			return cand[best].r, cand[best].scale, true
		}
	}
	for _, m := range cand {
		if m.primary {
			return m.r, m.scale, true
		}
	}
	if len(cand) > 0 {
		return cand[0].r, cand[0].scale, true
	}
	for _, m := range list {
		if m.primary {
			return m.r, m.scale, true
		}
	}
	return list[0].r, list[0].scale, true
}
