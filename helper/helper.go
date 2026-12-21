// Package helper is the local side of the streamer's page: a WebSocket on
// 127.0.0.1 through which the page asks for viewers' pointers to be drawn on
// the real screen, and for remote-control input to be performed.
//
// Protocol (JSON text frames):
//
//	helper -> page  {"type":"hello","version":"..","overlay":true,"control":true,"marksInVideo":true,"chat":true,"pauseKey":true}
//	                (marksInVideo: pointers drawn here show up in a shared screen)
//	page -> helper  {"type":"pause","on":true,"label":"PAUSADO","aspect":..,"thumb":..}
//	helper -> page  {"type":"pauseKey"}   (the Pause key, pressed anywhere)
//	page -> helper  {"type":"overlay","x":..,"y":..,"name":"Ana","color":"#22aa88","aspect":1.78,"thumb":"<base64>"}
//	page -> helper  {"type":"draw","owner":3,"stroke":7,"pts":[x,y,x,y..],"color":"#22aa88","aspect":..,"thumb":..}
//	page -> helper  {"type":"clear","owner":3}   (no owner: the whole board)
//	page -> helper  {"type":"chat","name":"Ana","text":"oi","color":"#22aa88","aspect":..,"thumb":..}
//	page -> helper  {"type":"chatClear"}
//	page -> helper  {"type":"control","on":true,"aspect":..,"thumb":..,"label":"Ana controla este PC"}
//	helper -> page  {"type":"control","on":true} | {"type":"control","on":false,"reason":".."}
//	page -> helper  {"type":"input","t":"m"|"b"|"w"|"k",..}
//	helper -> page  {"type":"controlEnded","reason":"esc"}
//	page -> helper  {"type":"control","on":false}
//
// Only pages from allowed origins may connect: localhost and the configured
// site. Any website could otherwise drive this socket.
package helper

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

// Port the page connects to. Different from ptt-helper's 37373 so both can run.
const Port = 37380

// Options for Run.
type Options struct {
	Version string
	// Origins allowed besides localhost, e.g. "https://tela.example.com".
	Origins []string
	// Read on each connection, besides Origins: for a site that can change
	// while running.
	MoreOrigins func() []string
	// Print remote-control input instead of performing it (testing).
	DryRun bool
}

// Status is what the tray shows.
type Status struct {
	Pages   int32
	Overlay bool
	Control bool
}

const overlayMax = 10

// Run serves the helper socket until ctx ends.
func Run(ctx context.Context, opts Options, st *Status) error {
	p := startPlatform(opts.DryRun)
	st.Overlay, st.Control = p.overlay, p.control

	allowed := map[string]bool{}
	for _, o := range opts.Origins {
		if n := normalizeOrigin(o); n != "" {
			allowed[n] = true
		}
	}
	var nextID atomic.Uint64
	var pagesMu sync.Mutex
	pages := map[uint64]func(string){}
	p.onPauseKey(func() {
		pagesMu.Lock()
		defer pagesMu.Unlock()
		log.Printf("helper: Pause key, %d page(s)", len(pages))
		for _, notify := range pages {
			notify(`{"type":"pauseKey"}`)
		}
	})
	register := func(id uint64, notify func(string)) func() {
		pagesMu.Lock()
		pages[id] = notify
		pagesMu.Unlock()
		return func() {
			pagesMu.Lock()
			delete(pages, id)
			pagesMu.Unlock()
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		ok := originAllowed(origin, allowed)
		if !ok && opts.MoreOrigins != nil {
			more := map[string]bool{}
			for _, o := range opts.MoreOrigins() {
				more[normalizeOrigin(o)] = true
			}
			ok = originAllowed(origin, more)
		}
		if !ok {
			log.Printf("helper: refused page from %q", origin)
			http.Error(w, "origin not allowed", http.StatusForbidden)
			return
		}
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		id := nextID.Add(1)
		atomic.AddInt32(&st.Pages, 1)
		defer atomic.AddInt32(&st.Pages, -1)
		serve(r.Context(), c, id, origin, opts, p, st, register)
	})
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", Port))
	if err != nil {
		return fmt.Errorf("helper: cannot listen on 127.0.0.1:%d (already running?): %w", Port, err)
	}
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		srv.Close()
	}()
	log.Printf("helper: listening on ws://127.0.0.1:%d (pointers: %v, remote control: %v)", Port, p.overlay, p.control)
	if err := srv.Serve(ln); err != http.ErrServerClosed {
		return err
	}
	return nil
}

func normalizeOrigin(o string) string {
	return strings.TrimRight(strings.ToLower(strings.TrimSpace(o)), "/")
}

func originAllowed(origin string, allowed map[string]bool) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	h := u.Hostname()
	if h == "localhost" || h == "127.0.0.1" || h == "::1" {
		return true
	}
	return allowed[normalizeOrigin(origin)]
}

func serve(ctx context.Context, c *websocket.Conn, id uint64, origin string, opts Options, p platform, st *Status, register func(uint64, func(string)) func()) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	c.SetReadLimit(16 << 10)
	log.Printf("helper: page connected: %s", origin)
	out := make(chan string, 64)
	var once sync.Once
	notify := func(s string) {
		select {
		case out <- s:
		default:
		}
	}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case s := <-out:
				if c.Write(ctx, websocket.MessageText, []byte(s)) != nil {
					cancel()
					return
				}
			}
		}
	}()
	notify(fmt.Sprintf(`{"type":"hello","version":%q,"overlay":%v,"control":%v,"marksInVideo":%v,"chat":%v,"pauseKey":%v}`, opts.Version, p.overlay, p.control, p.overlay, p.overlay, p.pauseKey))
	defer register(id, notify)()

	var pings []time.Time
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			break
		}
		var v map[string]any
		if json.Unmarshal(data, &v) != nil {
			continue
		}
		switch v["type"] {
		case "overlay":
			if !p.overlay {
				continue
			}
			now := time.Now()
			kept := pings[:0]
			for _, t := range pings {
				if now.Sub(t) < time.Second {
					kept = append(kept, t)
				}
			}
			pings = kept
			if len(pings) >= overlayMax {
				continue
			}
			pings = append(pings, now)
			x, _ := v["x"].(float64)
			y, _ := v["y"].(float64)
			if x < 0 || x > 1 || y < 0 || y > 1 {
				continue
			}
			name, _ := v["name"].(string)
			name = cleanText(name, 32)
			if name == "" {
				name = "?"
			}
			color := parseColor(v["color"])
			aspect, _ := v["aspect"].(float64)
			p.ping(x, y, name, color, aspect, decodeThumb(v["thumb"]))
		case "draw":
			owner, ok1 := v["owner"].(float64)
			stroke, ok2 := v["stroke"].(float64)
			pts := boardPoints(v["pts"])
			if !p.overlay || !ok1 || !ok2 || owner < 0 || pts == nil {
				continue
			}
			aspect, _ := v["aspect"].(float64)
			p.draw(id, strokeKey{int(owner), int(stroke)}, parseColor(v["color"]), pts, aspect, decodeThumb(v["thumb"]))
		case "chat":
			name, _ := v["name"].(string)
			text, _ := v["text"].(string)
			name, text = cleanText(name, 32), cleanText(text, 500)
			if !p.overlay || name == "" || text == "" {
				continue
			}
			aspect, _ := v["aspect"].(float64)
			p.chat(id, name, text, parseColor(v["color"]), aspect, decodeThumb(v["thumb"]))
		case "chatClear":
			p.clearChat(id)
		case "clear":
			owner := -1
			if f, ok := v["owner"].(float64); ok && f >= 0 {
				owner = int(f)
			}
			p.clearBoard(id, owner)
		case "control":
			on, _ := v["on"].(bool)
			if !on {
				p.controlStop(id)
				notify(`{"type":"control","on":false,"reason":"stopped"}`)
				continue
			}
			if !p.control {
				notify(`{"type":"control","on":false,"reason":"unsupported"}`)
				continue
			}
			aspect, _ := v["aspect"].(float64)
			label, _ := v["label"].(string)
			if err := p.controlStart(id, notify, aspect, decodeThumb(v["thumb"]), cleanText(label, 120)); err != nil {
				notify(fmt.Sprintf(`{"type":"control","on":false,"reason":%q}`, err.Error()))
				continue
			}
			notify(`{"type":"control","on":true}`)
		case "pause":
			on, _ := v["on"].(bool)
			label, _ := v["label"].(string)
			label = cleanText(label, 80)
			if on && label == "" {
				continue
			}
			aspect, _ := v["aspect"].(float64)
			p.pause(id, on, label, aspect, decodeThumb(v["thumb"]))
		case "input":
			if p.control {
				p.controlInput(id, v)
			}
		}
	}
	once.Do(func() {
		// A page that goes away mid-session must not leave a viewer in control.
		p.controlStop(id)
		p.clearBoard(id, -1)
		p.clearChat(id)
		p.pause(id, false, "", 0, nil)
	})
	c.Close(websocket.StatusNormalClosure, "")
	log.Printf("helper: page disconnected: %s", origin)
}

func cleanText(s string, max int) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if r < 32 || r == 127 {
			continue
		}
		if n >= max {
			break
		}
		b.WriteRune(r)
		n++
	}
	return strings.TrimSpace(b.String())
}

func parseColor(v any) [3]uint8 {
	s, _ := v.(string)
	var r, g, b uint8
	if len(s) == 7 && s[0] == '#' {
		if _, err := fmt.Sscanf(s[1:], "%02x%02x%02x", &r, &g, &b); err == nil {
			return [3]uint8{r, g, b}
		}
	}
	return [3]uint8{45, 212, 191}
}

func decodeThumb(v any) []byte {
	s, _ := v.(string)
	if s == "" || len(s) > 4096 {
		return nil
	}
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) != thumbW*thumbH {
		return nil
	}
	return b
}

// platform is what the OS layer provides.
type platform struct {
	overlay, control bool
	pauseKey         bool // the Pause key is watched: see onPauseKey
	ping             func(x, y float64, name string, color [3]uint8, aspect float64, thumb []byte)
	draw             func(conn uint64, key strokeKey, color [3]uint8, pts []float64, aspect float64, thumb []byte)
	clearBoard       func(conn uint64, owner int)
	chat             func(conn uint64, name, text string, color [3]uint8, aspect float64, thumb []byte)
	clearChat        func(conn uint64)
	controlStart     func(owner uint64, notify func(string), aspect float64, thumb []byte, label string) error
	controlStop      func(owner uint64)
	controlInput     func(owner uint64, v map[string]any)
	pause            func(conn uint64, on bool, label string, aspect float64, thumb []byte)
	onPauseKey       func(func())
}
