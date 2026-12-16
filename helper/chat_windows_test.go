package helper

import (
	"strings"
	"testing"
	"time"
)

func TestChatLayout(t *testing.T) {
	if f := loadChatFonts(); f.regular == nil {
		t.Skip("no system fonts")
	}
	inner := (chatWidth - 2*chatPadX) * 1.0
	for _, text := range []string{"oi", strings.Repeat("palavra ", 60), strings.Repeat("x", 500), "🙂 日本 ok", "\U0001F9FF"} {
		lines, w := layoutChat("Ana", text, 1, inner)
		if len(lines) == 0 || len(lines) > chatMaxLines || w > inner+1 {
			t.Errorf("%.20q: %d lines, %.0f px wide (max %.0f)", text, len(lines), w, inner)
		}
	}
	now := time.Now()
	items := []*chatItem{{now, "Ana", strings.Repeat("y", 400), [3]uint8{1, 2, 3}}, {now, "Bia", "oi", [3]uint8{1, 2, 3}}}
	if h := renderChat(items, 1, now, 60).Bounds().Dy(); h > 60 {
		t.Errorf("stack is %d px tall, over the limit", h)
	}
}
