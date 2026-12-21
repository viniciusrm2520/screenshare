//go:build windows

package helper

import (
	"fmt"
	"log"
	"sync"
	"syscall"
)

const (
	thumbW = ThumbW
	thumbH = ThumbH
)

var newCallback = syscall.NewCallback

// The page that paused: only it takes the banner away.
var (
	pauseMu    sync.Mutex
	pauseOwner uint64
)

func startPlatform(dryRun bool) platform {
	SetDPIAware()
	o := StartOverlay()
	p := platform{
		overlay: o != nil,
		ping: func(x, y float64, name string, color [3]uint8, aspect float64, thumb []byte) {
			mon, scale, ok := PickMonitor(aspect, thumb)
			if !ok || o == nil {
				log.Printf("helper: pointer from %s: no matching monitor", name)
				return
			}
			log.Printf("helper: pointer from %s at %.3f,%.3f on monitor %d,%d %dx%d", name, x, y, mon.Left, mon.Top, mon.Right-mon.Left, mon.Bottom-mon.Top)
			o.Ping(mon, scale, x, y, name, color)
		},
		draw: func(conn uint64, key strokeKey, color [3]uint8, pts []float64, aspect float64, thumb []byte) {
			if o != nil {
				o.Draw(conn, key, color, pts, aspect, thumb)
			}
		},
		clearBoard: func(conn uint64, owner int) {
			if o != nil {
				o.ClearBoard(conn, owner)
			}
		},
		chat: func(conn uint64, name, text string, color [3]uint8, aspect float64, thumb []byte) {
			if mon, scale, ok := PickMonitor(aspect, thumb); ok && o != nil {
				o.Chat(conn, mon, scale, name, text, color)
			}
		},
		clearChat: func(conn uint64) {
			if o != nil {
				o.ClearChat(conn)
			}
		},
		controlStart: func(uint64, func(string), float64, []byte, string) error { return fmt.Errorf("unsupported") },
		controlStop:  func(uint64) {},
		controlInput: func(uint64, map[string]any) {},
		pause: func(conn uint64, on bool, label string, aspect float64, thumb []byte) {
			if o == nil {
				return
			}
			pauseMu.Lock()
			defer pauseMu.Unlock()
			if !on {
				if pauseOwner == conn {
					pauseOwner = 0
					o.Paused(rect{}, 1, "")
				}
				return
			}
			if mon, scale, ok := PickMonitor(aspect, thumb); ok {
				pauseOwner = conn
				o.Paused(mon, scale, label)
			}
		},
		onPauseKey: func(func()) {},
	}
	if initControl(o, dryRun) {
		p.control = true
		p.pauseKey = true
		p.onPauseKey = func(f func()) { pauseKeyPressed.Store(&f) }
		p.controlStart = ctl.start
		p.controlStop = ctl.stop
		p.controlInput = ctl.input
	}
	return p
}
