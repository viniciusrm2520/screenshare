package helper

import "testing"

func TestScancode(t *testing.T) {
	cases := []struct {
		code string
		scan uint16
		ext  bool
		ok   bool
	}{
		{"KeyA", 0x1E, false, true},
		{"KeyZ", 0x2C, false, true},
		{"Digit1", 0x02, false, true},
		{"Digit0", 0x0B, false, true},
		{"F1", 0x3B, false, true},
		{"F12", 0x58, false, true},
		{"Escape", 0x01, false, true},
		{"ArrowUp", 0x48, true, true},
		{"NumpadEnter", 0x1C, true, true},
		{"IntlRo", 0x73, false, true},
		{"F13", 0, false, false},
		{"Key", 0, false, false},
		{"Digit10", 0, false, false},
		{"Bogus", 0, false, false},
	}
	for _, c := range cases {
		scan, ext, ok := Scancode(c.code)
		if scan != c.scan || ext != c.ext || ok != c.ok {
			t.Errorf("Scancode(%q) = %#x,%v,%v want %#x,%v,%v", c.code, scan, ext, ok, c.scan, c.ext, c.ok)
		}
	}
}
