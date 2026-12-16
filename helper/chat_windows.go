package helper

import (
	"image"
	"log"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/fogleman/gg"
	"github.com/golang/freetype/truetype"
	"golang.org/x/image/font"
)

// Chat messages on the streamer's screen: a stack of bubbles at the bottom
// left of the shared monitor, each gone after a while. Like the pointers, it
// is click-through and part of the shared picture.

const (
	chatLife     = 12 * time.Second
	chatFade     = time.Second
	chatMax      = 6
	chatWidth    = 400.0 // px at scale 1, as are the ones below
	chatText     = 16.0
	chatLineH    = 22.0
	chatPadX     = 11.0
	chatPadY     = 6.0
	chatGap      = 6.0
	chatMargin   = 16.0
	chatTaskbar  = 56.0 // keeps clear of the taskbar
	chatMaxLines = 5
)

type chatItem struct {
	born  time.Time
	name  string
	text  string
	color [3]uint8
}

type chatStack struct {
	conn  uint64
	hwnd  uintptr
	mon   rect
	scale float64
	items []*chatItem
	dirty bool
}

var theChat *chatStack

// Chat adds a message to the stack on `mon`.
func (o *Overlay) Chat(conn uint64, mon rect, scale float64, name, text string, color [3]uint8) {
	o.post(func() {
		if theChat != nil && (theChat.conn != conn || theChat.mon != mon) {
			closeChat()
		}
		if theChat == nil {
			hwnd := createLayered(mon.Left, mon.Top, 1, 1)
			if hwnd == 0 {
				log.Printf("helper: chat: cannot create the window")
				return
			}
			theChat = &chatStack{conn: conn, hwnd: hwnd, mon: mon, scale: scale}
		}
		c := theChat
		c.items = append(c.items, &chatItem{time.Now(), name, text, color})
		if len(c.items) > chatMax {
			c.items = c.items[1:]
		}
		c.dirty = true
		c.tick(time.Now())
		show(c.hwnd)
	})
}

// ClearChat removes the stack of one page.
func (o *Overlay) ClearChat(conn uint64) {
	o.post(func() {
		if theChat != nil && theChat.conn == conn {
			closeChat()
		}
	})
}

func closeChat() {
	if theChat != nil {
		procDestroyWindow.Call(theChat.hwnd)
		theChat = nil
	}
}

// tick drops old messages and repaints when something changed or is fading.
func (c *chatStack) tick(now time.Time) {
	kept := c.items[:0]
	for _, it := range c.items {
		age := now.Sub(it.born)
		if age >= chatLife {
			c.dirty = true
			continue
		}
		if age > chatLife-chatFade {
			c.dirty = true
		}
		kept = append(kept, it)
	}
	c.items = kept
	if len(c.items) == 0 {
		closeChat()
		return
	}
	if !c.dirty {
		return
	}
	c.dirty = false
	s := c.scale
	img := renderChat(c.items, s, now, float64(c.mon.h())-(chatTaskbar+chatMargin)*s)
	w, h := int32(img.Bounds().Dx()), int32(img.Bounds().Dy())
	origin := point{c.mon.Left + int32(chatMargin*s), c.mon.Bottom - int32(chatTaskbar*s) - h}
	present(c.hwnd, origin, w, h, img)
}

// renderChat draws the stack, newest at the bottom, no taller than maxH: the
// oldest messages are left out.
func renderChat(items []*chatItem, s float64, now time.Time, maxH float64) *image.RGBA {
	type bubble struct {
		it    *chatItem
		lines []chatLine
		w, h  float64
	}
	inner := (chatWidth - 2*chatPadX) * s
	var list []bubble
	total, width := 0.0, 1.0
	for i := len(items) - 1; i >= 0; i-- {
		lines, w := layoutChat(items[i].name, items[i].text, s, inner)
		b := bubble{items[i], lines, w + 2*chatPadX*s, float64(len(lines))*chatLineH*s + 2*chatPadY*s}
		if len(list) > 0 && total+b.h+chatGap*s > maxH {
			break
		}
		total += b.h + chatGap*s
		width = math.Max(width, b.w)
		list = append(list, b)
	}
	dc := gg.NewContext(int(math.Ceil(width)), int(math.Ceil(total)))
	y := total
	for _, b := range list {
		y -= b.h + chatGap*s
		fade := clamp01(float64(chatLife-now.Sub(b.it.born)) / float64(chatFade))
		dc.SetRGBA(0, 0, 0, 0.66*fade)
		dc.DrawRoundedRectangle(0, y, b.w, b.h, 9*s)
		dc.Fill()
		for i, ln := range b.lines {
			x, base := chatPadX*s, y+chatPadY*s+(float64(i)+0.74)*chatLineH*s
			for _, r := range ln {
				dc.SetFontFace(r.face)
				if r.name {
					dc.SetRGBA(float64(b.it.color[0])/255, float64(b.it.color[1])/255, float64(b.it.color[2])/255, fade)
				} else {
					dc.SetRGBA(1, 1, 1, fade)
				}
				dc.DrawString(string(r.r), x, base)
				x += r.w
			}
		}
	}
	return dc.Image().(*image.RGBA)
}

type chatGlyph struct {
	r    rune
	face font.Face
	w    float64
	name bool
}

type chatLine []chatGlyph

func (l chatLine) width() (w float64) {
	for _, g := range l {
		w += g.w
	}
	return w
}

// layoutChat breaks "name text" into lines, at spaces when possible.
func layoutChat(name, text string, s, inner float64) ([]chatLine, float64) {
	var all []chatGlyph
	add := func(str string, fonts []*truetype.Font, isName bool) (drawn bool) {
		for _, r := range str {
			for _, f := range fonts {
				if f == nil || f.Index(r) == 0 {
					continue
				}
				fc := chatFace(f, chatText*s)
				adv, _ := fc.GlyphAdvance(r)
				all = append(all, chatGlyph{r, fc, float64(adv) / 64, isName})
				drawn = drawn || !unicode.IsSpace(r)
				break
			}
		}
		return drawn
	}
	fonts := loadChatFonts()
	add(name+"  ", []*truetype.Font{fonts.bold, fonts.regular, fonts.symbol}, true)
	body := []*truetype.Font{fonts.regular, fonts.symbol}
	if !add(strings.TrimSpace(text), body, false) {
		add("(mensagem no chat)", body, false) // nothing these fonts can draw
	}

	var lines []chatLine
	for len(all) > 0 {
		n, space, w := 0, -1, 0.0
		for n < len(all) && (n == 0 || w+all[n].w <= inner) {
			if all[n].r == ' ' {
				space = n
			}
			w += all[n].w
			n++
		}
		if n < len(all) && all[n].r != ' ' && space > 0 {
			n = space
		}
		lines = append(lines, chatLine(all[:n]))
		all = all[n:]
		for len(all) > 0 && all[0].r == ' ' {
			all = all[1:]
		}
		if len(lines) == chatMaxLines && len(all) > 0 {
			last := lines[chatMaxLines-1]
			fc := chatFace(fonts.regular, chatText*s)
			adv, _ := fc.GlyphAdvance('…')
			dots := chatGlyph{'…', fc, float64(adv) / 64, false}
			for len(last) > 0 && last.width()+dots.w > inner {
				last = last[:len(last)-1]
			}
			lines[chatMaxLines-1] = append(append(chatLine{}, last...), dots)
			break
		}
	}
	width := 0.0
	for _, l := range lines {
		width = math.Max(width, l.width())
	}
	return lines, width
}

// Segoe UI has no emoji; Segoe UI Symbol has plain ones.
type chatFontSet struct{ bold, regular, symbol *truetype.Font }

var (
	chatFonts *chatFontSet
	chatFaces = map[chatFaceKey]font.Face{}
)

type chatFaceKey struct {
	f  *truetype.Font
	px int
}

func loadChatFonts() *chatFontSet {
	if chatFonts == nil {
		dir := os.Getenv("WINDIR")
		if dir == "" {
			dir = `C:\Windows`
		}
		first := func(names ...string) *truetype.Font {
			for _, n := range names {
				if b, err := os.ReadFile(filepath.Join(dir, "Fonts", n)); err == nil {
					if f, err := truetype.Parse(b); err == nil {
						return f
					}
				}
			}
			return nil
		}
		chatFonts = &chatFontSet{
			bold:    first("segoeuib.ttf", "arialbd.ttf"),
			regular: first("segoeui.ttf", "arial.ttf"),
			symbol:  first("seguisym.ttf"),
		}
	}
	return chatFonts
}

func chatFace(f *truetype.Font, px float64) font.Face {
	k := chatFaceKey{f, int(math.Round(px * 4))}
	if fc, ok := chatFaces[k]; ok {
		return fc
	}
	fc := truetype.NewFace(f, &truetype.Options{Size: px, Hinting: font.HintingFull})
	chatFaces[k] = fc
	return fc
}
