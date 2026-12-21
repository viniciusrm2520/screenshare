//go:build windows

package helper

import (
	"fmt"
	"log"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

// Remote control: a viewer the streamer accepted drives the mouse and
// keyboard. Rails enforced here, not trusted to the page:
//   - nothing is injected unless a session is open, and only by its owner;
//   - positions are fractions of the shared monitor, clamped to it;
//   - a physical (not injected) Esc ends the session at once;
//   - a red banner names who is in control;
//   - every held key and button is released however the session ends.

const inputMaxPerSec = 400
const wmPanic = wmApp + 7
const wmPauseKey = wmApp + 8

type session struct {
	owner   uint64
	notify  func(string)
	mon     rect
	keys    [][2]uint16 // scan, extended
	buttons [3]bool
	window  time.Time
	count   int
}

type control struct {
	mu      sync.Mutex
	s       *session
	overlay *Overlay
	hookTID uint32
	dryRun  bool
}

var ctl = &control{}

var hookCB = newCallback(func(code, wp uintptr, kb *kbdLLHook) uintptr {
	if int32(code) >= 0 && (wp == wmKeyDown || wp == wmSysKeyDown) {
		if kb.VKCode == vkEscape && kb.Flags&llkhfInjected == 0 {
			// Releasing keys injects input: never from inside the hook.
			procPostThreadMessageW.Call(uintptr(ctl.hookTID), wmPanic, 0, 0)
		}
		if kb.VKCode == vkPause && kb.Flags&llkhfInjected == 0 {
			procPostThreadMessageW.Call(uintptr(ctl.hookTID), wmPauseKey, 0, 0)
		}
	}
	r, _, _ := procCallNextHookEx.Call(0, code, wp, uintptr(unsafe.Pointer(kb)))
	return r
})

// pauseKeyPressed runs on the hook's thread when the physical Pause key is
// pressed anywhere: the streamer can pause from inside a game.
var pauseKeyPressed atomic.Pointer[func()]

// initControl starts the Esc watcher; false if the hook can't be installed.
func initControl(o *Overlay, dryRun bool) bool {
	ctl.overlay = o
	ctl.dryRun = dryRun
	ready := make(chan bool)
	go func() {
		runtime.LockOSThread()
		var m msg
		procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, pmNoRemove)
		h, _, _ := procSetWindowsHookExW.Call(whKeyboardLL, hookCB, moduleHandle(), 0)
		if h == 0 {
			ready <- false
			return
		}
		ctl.hookTID = currentThreadID()
		ready <- true
		for {
			r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(r) <= 0 {
				return
			}
			if m.Message == wmPanic && m.Hwnd == 0 {
				ctl.endAny("esc")
				continue
			}
			if m.Message == wmPauseKey && m.Hwnd == 0 {
				if f := pauseKeyPressed.Load(); f != nil {
					(*f)()
				}
				continue
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
	}()
	return <-ready
}

func (c *control) start(owner uint64, notify func(string), aspect float64, thumb []byte, label string) error {
	mon, scale, ok := PickMonitor(aspect, thumb)
	if !ok {
		return fmt.Errorf("no-monitor")
	}
	c.endAny("replaced")
	c.mu.Lock()
	c.s = &session{owner: owner, notify: notify, mon: mon, window: time.Now()}
	c.mu.Unlock()
	if c.overlay != nil {
		c.overlay.Banner(mon, scale, label)
	}
	log.Printf("helper: remote control started on monitor %d,%d %dx%d", mon.Left, mon.Top, mon.w(), mon.h())
	return nil
}

func (c *control) stop(owner uint64) {
	c.mu.Lock()
	s := c.s
	if s == nil || s.owner != owner {
		c.mu.Unlock()
		return
	}
	c.s = nil
	c.mu.Unlock()
	c.finish(s)
}

func (c *control) endAny(reason string) {
	c.mu.Lock()
	s := c.s
	c.s = nil
	c.mu.Unlock()
	if s != nil {
		s.notify(fmt.Sprintf(`{"type":"controlEnded","reason":%q}`, reason))
		c.finish(s)
	}
}

func (c *control) finish(s *session) {
	for i := len(s.keys) - 1; i >= 0; i-- {
		sendKey(s.keys[i][0], s.keys[i][1] != 0, false)
	}
	for b, held := range s.buttons {
		if held {
			sendButton(b, false)
		}
	}
	if c.overlay != nil {
		c.overlay.Banner(rect{}, 1, "")
	}
	log.Printf("helper: remote control ended")
}

// input is one {"type":"input",...} message from page `owner`.
func (c *control) input(owner uint64, v map[string]any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.s
	if s == nil || s.owner != owner {
		return
	}
	if time.Since(s.window) >= time.Second {
		s.window = time.Now()
		s.count = 0
	}
	s.count++
	kind, _ := v["t"].(string)
	if s.count > inputMaxPerSec && kind == "m" {
		return
	}
	if c.dryRun {
		log.Printf("helper: input %v", v)
		return
	}
	num := func(k string) (float64, bool) {
		f, ok := v[k].(float64)
		return f, ok
	}
	pos := func() (float64, float64, bool) {
		x, ok1 := num("x")
		y, ok2 := num("y")
		return clamp01(x), clamp01(y), ok1 && ok2
	}
	switch kind {
	case "m":
		if x, y, ok := pos(); ok {
			moveTo(s.mon, x, y)
		}
	case "b":
		b, ok := num("b")
		if !ok || b < 0 || b > 2 {
			return
		}
		down, _ := v["d"].(bool)
		if x, y, ok := pos(); ok {
			moveTo(s.mon, x, y)
		}
		if s.buttons[int(b)] != down {
			s.buttons[int(b)] = down
			sendButton(int(b), down)
		}
	case "w":
		dy, _ := num("dy")
		dx, _ := num("dx")
		dy = max(-1200, min(1200, dy))
		dx = max(-1200, min(1200, dx))
		if dy != 0 {
			sendMouse(0, 0, uint32(int32(-dy)), mouseWheel)
		}
		if dx != 0 {
			sendMouse(0, 0, uint32(int32(dx)), mouseHWheel)
		}
	case "k":
		code, _ := v["c"].(string)
		scan, ext, ok := Scancode(code)
		if !ok {
			return
		}
		down, _ := v["d"].(bool)
		var e uint16
		if ext {
			e = 1
		}
		key := [2]uint16{scan, e}
		idx := -1
		for i, k := range s.keys {
			if k == key {
				idx = i
			}
		}
		switch {
		case down && idx < 0:
			s.keys = append(s.keys, key)
		case !down && idx >= 0:
			s.keys = append(s.keys[:idx], s.keys[idx+1:]...)
		case !down && idx < 0:
			return
		}
		sendKey(scan, ext, down)
	}
}

// moveTo sets the exact pixel (SendInput's normalized coordinates drift on
// mixed-DPI desktops), then a zero relative move so input-event watchers
// see the mouse move too.
func moveTo(m rect, x, y float64) {
	px := m.Left + int32(x*float64(max(m.w()-1, 0))+0.5)
	py := m.Top + int32(y*float64(max(m.h()-1, 0))+0.5)
	procSetCursorPos.Call(uintptr(px), uintptr(py))
	sendMouse(0, 0, 0, mouseMove)
}

func sendButton(b int, down bool) {
	flags := map[[2]int]uint32{
		{0, 1}: mouseLeftDown, {0, 0}: mouseLeftUp,
		{1, 1}: mouseMiddleDown, {1, 0}: mouseMiddleUp,
		{2, 1}: mouseRightDown, {2, 0}: mouseRightUp,
	}
	d := 0
	if down {
		d = 1
	}
	sendMouse(0, 0, 0, flags[[2]int{b, d}])
}

func sendMouse(dx, dy int32, data, flags uint32) {
	var in input
	in.Type = inputMouse
	*(*mouseInput)(unsafe.Pointer(&in.U[0])) = mouseInput{DX: dx, DY: dy, MouseData: data, Flags: flags}
	procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
}

func sendKey(scan uint16, ext, down bool) {
	flags := uint32(keyScancode)
	if ext {
		flags |= keyExtended
	}
	if !down {
		flags |= keyUp
	}
	var in input
	in.Type = inputKeyboard
	*(*keybdInput)(unsafe.Pointer(&in.U[0])) = keybdInput{Scan: scan, Flags: flags}
	procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
}

var letters = [26]uint16{0x1E, 0x30, 0x2E, 0x20, 0x12, 0x21, 0x22, 0x23, 0x17, 0x24, 0x25, 0x26, 0x32,
	0x31, 0x18, 0x19, 0x10, 0x13, 0x1F, 0x14, 0x16, 0x2F, 0x11, 0x2D, 0x15, 0x2C}

var namedKeys = map[string][2]uint16{
	"Escape": {0x01, 0}, "Minus": {0x0C, 0}, "Equal": {0x0D, 0}, "Backspace": {0x0E, 0}, "Tab": {0x0F, 0},
	"BracketLeft": {0x1A, 0}, "BracketRight": {0x1B, 0}, "Enter": {0x1C, 0}, "ControlLeft": {0x1D, 0},
	"Semicolon": {0x27, 0}, "Quote": {0x28, 0}, "Backquote": {0x29, 0}, "ShiftLeft": {0x2A, 0},
	"Backslash": {0x2B, 0}, "Comma": {0x33, 0}, "Period": {0x34, 0}, "Slash": {0x35, 0},
	"ShiftRight": {0x36, 0}, "NumpadMultiply": {0x37, 0}, "AltLeft": {0x38, 0}, "Space": {0x39, 0},
	"CapsLock": {0x3A, 0}, "NumLock": {0x45, 1}, "ScrollLock": {0x46, 0}, "Numpad7": {0x47, 0},
	"Numpad8": {0x48, 0}, "Numpad9": {0x49, 0}, "NumpadSubtract": {0x4A, 0}, "Numpad4": {0x4B, 0},
	"Numpad5": {0x4C, 0}, "Numpad6": {0x4D, 0}, "NumpadAdd": {0x4E, 0}, "Numpad1": {0x4F, 0},
	"Numpad2": {0x50, 0}, "Numpad3": {0x51, 0}, "Numpad0": {0x52, 0}, "NumpadDecimal": {0x53, 0},
	"IntlBackslash": {0x56, 0}, "IntlRo": {0x73, 0}, "NumpadComma": {0x7E, 0},
	"NumpadEnter": {0x1C, 1}, "ControlRight": {0x1D, 1}, "NumpadDivide": {0x35, 1},
	"PrintScreen": {0x37, 1}, "AltRight": {0x38, 1}, "Home": {0x47, 1}, "ArrowUp": {0x48, 1},
	"PageUp": {0x49, 1}, "ArrowLeft": {0x4B, 1}, "ArrowRight": {0x4D, 1}, "End": {0x4F, 1},
	"ArrowDown": {0x50, 1}, "PageDown": {0x51, 1}, "Insert": {0x52, 1}, "Delete": {0x53, 1},
	"MetaLeft": {0x5B, 1}, "MetaRight": {0x5C, 1}, "ContextMenu": {0x5D, 1},
}

// Scancode maps KeyboardEvent.code to a set-1 scan code: physical keys, so
// the streamer's own keyboard layout decides the character.
func Scancode(code string) (uint16, bool, bool) {
	if l, ok := strings.CutPrefix(code, "Key"); ok {
		if len(l) == 1 && l[0] >= 'A' && l[0] <= 'Z' {
			return letters[l[0]-'A'], false, true
		}
		return 0, false, false
	}
	if d, ok := strings.CutPrefix(code, "Digit"); ok {
		n, err := strconv.Atoi(d)
		if err != nil || n < 0 || n > 9 || len(d) != 1 {
			return 0, false, false
		}
		if n == 0 {
			return 0x0B, false, true
		}
		return uint16(0x01 + n), false, true
	}
	if f, ok := strings.CutPrefix(code, "F"); ok {
		if n, err := strconv.Atoi(f); err == nil {
			switch {
			case n >= 1 && n <= 10:
				return uint16(0x3A + n), false, true
			case n == 11:
				return 0x57, false, true
			case n == 12:
				return 0x58, false, true
			}
			return 0, false, false
		}
	}
	if k, ok := namedKeys[code]; ok {
		return k[0], k[1] != 0, true
	}
	return 0, false, false
}
