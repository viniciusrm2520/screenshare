//go:build !windows

package helper

import "fmt"

const (
	thumbW = 32
	thumbH = 18
)

// Other systems: no on-screen pointers and no remote control (the page is
// told so in "hello"); the tray and the site still work.
func startPlatform(bool) platform {
	return platform{
		ping:         func(float64, float64, string, [3]uint8, float64, []byte) {},
		draw:         func(uint64, strokeKey, [3]uint8, []float64, float64, []byte) {},
		clearBoard:   func(uint64, int) {},
		chat:         func(uint64, string, string, [3]uint8, float64, []byte) {},
		clearChat:    func(uint64) {},
		controlStart: func(uint64, func(string), float64, []byte, string) error { return fmt.Errorf("unsupported") },
		controlStop:  func(uint64) {},
		controlInput: func(uint64, map[string]any) {},
		pause:        func(uint64, bool, string, float64, []byte) {},
		onPauseKey:   func(func()) {},
	}
}
