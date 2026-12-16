package helper

import (
	"image"
	"log"
	"unsafe"
)

// board is the whiteboard on screen: one click-through window over the whole
// shared monitor, there only while something is drawn. Used on the overlay
// thread alone.
type board struct {
	*boardCanvas
	conn     uint64 // the page it belongs to
	mon      rect
	hwnd     uintptr
	mem, bmp uintptr
	old      uintptr
	bits     []byte
}

var theBoard *board

type updateLayeredInfo struct {
	Size   uint32
	DcDst  uintptr
	PtDst  *point
	Extent *size
	DcSrc  uintptr
	PtSrc  *point
	Key    uint32
	Blend  *blendFunction
	Flags  uint32
	Dirty  *rect
}

var procUpdateLayeredWindowIndirect = user32.NewProc("UpdateLayeredWindowIndirect")

// Draw adds points to a stroke. The monitor is picked when the board opens.
func (o *Overlay) Draw(conn uint64, key strokeKey, color [3]uint8, pts []float64, aspect float64, thumb []byte) {
	o.post(func() {
		if theBoard != nil && theBoard.conn != conn {
			closeBoard()
		}
		if theBoard == nil {
			mon, _, ok := PickMonitor(aspect, thumb)
			if !ok {
				return
			}
			if theBoard = openBoard(mon); theBoard == nil {
				log.Printf("helper: whiteboard: cannot create the window")
				return
			}
			theBoard.conn = conn
			log.Printf("helper: whiteboard opened on monitor %d,%d %dx%d", mon.Left, mon.Top, mon.w(), mon.h())
		}
		theBoard.add(key, color, pts)
	})
}

// ClearBoard removes one person's strokes (everyone's when owner < 0).
func (o *Overlay) ClearBoard(conn uint64, owner int) {
	o.post(func() {
		if theBoard != nil && theBoard.conn == conn && !theBoard.clear(owner) {
			closeBoard()
		}
	})
}

func openBoard(mon rect) *board {
	w, h := mon.w(), mon.h()
	screen, _, _ := procGetDC.Call(0)
	defer procReleaseDC.Call(0, screen)
	b := &board{mon: mon}
	b.mem, _, _ = procCreateCompatibleDC.Call(screen)
	var bi bitmapInfo
	bi.Header = bitmapInfoHeader{Width: w, Height: -h, Planes: 1, BitCount: 32, Compression: biRGB}
	bi.Header.Size = uint32(unsafe.Sizeof(bi.Header))
	var bits unsafe.Pointer
	b.bmp, _, _ = procCreateDIBSection.Call(screen, uintptr(unsafe.Pointer(&bi)), dibRGBColors, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if b.mem == 0 || b.bmp == 0 || bits == nil {
		b.free()
		return nil
	}
	b.bits = unsafe.Slice((*byte)(bits), int(w)*int(h)*4)
	b.old, _, _ = procSelectObject.Call(b.mem, b.bmp)
	if b.hwnd = createLayered(mon.Left, mon.Top, w, h); b.hwnd == 0 {
		b.free()
		return nil
	}
	b.boardCanvas = newBoardCanvas(int(w), int(h))
	b.dirty = image.Rect(0, 0, int(w), int(h))
	b.present()
	show(b.hwnd)
	return b
}

func closeBoard() {
	if theBoard != nil {
		theBoard.free()
		theBoard = nil
	}
}

func (b *board) free() {
	if b.hwnd != 0 {
		procDestroyWindow.Call(b.hwnd)
	}
	if b.old != 0 {
		procSelectObject.Call(b.mem, b.old)
	}
	b.bits = nil
	if b.bmp != 0 {
		procDeleteObject.Call(b.bmp)
	}
	if b.mem != 0 {
		procDeleteDC.Call(b.mem)
	}
}

// present sends what changed since last time to the screen.
func (b *board) present() {
	d := b.dirty
	if d.Empty() {
		return
	}
	b.dirty = image.Rectangle{}
	img := b.image()
	for y := d.Min.Y; y < d.Max.Y; y++ {
		i, end := img.PixOffset(d.Min.X, y), img.PixOffset(d.Max.X, y)
		src, dst := img.Pix[i:end], b.bits[i:end]
		for j := 0; j+3 < len(src); j += 4 {
			dst[j], dst[j+1], dst[j+2], dst[j+3] = src[j+2], src[j+1], src[j], src[j+3]
		}
	}
	pos, from, sz := point{b.mon.Left, b.mon.Top}, point{}, size{b.mon.w(), b.mon.h()}
	blend := blendFunction{0, 0, 255, 1}
	dirty := rect{int32(d.Min.X), int32(d.Min.Y), int32(d.Max.X), int32(d.Max.Y)}
	info := updateLayeredInfo{PtDst: &pos, Extent: &sz, DcSrc: b.mem, PtSrc: &from, Blend: &blend, Flags: ulwAlpha, Dirty: &dirty}
	info.Size = uint32(unsafe.Sizeof(info))
	if r, _, err := procUpdateLayeredWindowIndirect.Call(b.hwnd, uintptr(unsafe.Pointer(&info))); r == 0 {
		log.Printf("helper: whiteboard: %v", err)
	}
}
