// Package server hosts the web page and relays signaling between the people
// in a room. It never touches media: streams go browser to browser (WebRTC),
// through the TURN relay when a direct path fails.
//
// WebSocket protocol on /ws (JSON text frames):
//
//	client -> server  {"t":"join","room":"sala","name":"Ana"}
//	server -> client  {"t":"welcome","id":3,"peers":[{"id":1,"name":"Bia","live":true}],"ice":[...],"chat":[...],"more":true,"upload":"<token>"}
//	server -> others  {"t":"joined","peer":{"id":3,"name":"Ana","live":false}}
//	server -> others  {"t":"left","id":3}
//	client -> server  {"t":"live","on":true}             (started / stopped sharing)
//	server -> room    {"t":"live","id":3,"on":true}
//	client -> server  {"t":"signal","to":1,"data":{...}}  (WebRTC offer/answer/ICE, control)
//	server -> client  {"t":"signal","from":3,"data":{...}}
//	client -> server  {"t":"ping","stream":1,"x":0.4,"y":0.6}
//	server -> room    {"t":"ping","from":3,"stream":1,"x":0.4,"y":0.6}
//	client -> server  {"t":"draw","stream":1,"stroke":7,"pts":[x,y,x,y..]}  (whiteboard; same stroke: appended)
//	server -> others  {"t":"draw","from":3,"stream":1,"stroke":7,"pts":[..]}
//	client -> server  {"t":"clear","stream":1}  (own strokes; the streamer's clears everyone's)
//	server -> room    {"t":"clear","from":3,"stream":1}
//	client -> server  {"t":"chat","text":"oi"}
//	server -> room    {"t":"chat","n":12,"from":3,"name":"Ana","text":"oi","at":1700000000000}  (sender too)
//
//	client -> server  {"t":"history","before":12}  (older messages; n counts from 1 in each room)
//	server -> client  {"t":"history","chat":[...],"more":false}
//
// A chat message may carry an image sent before to POST /img (see images.go):
// "img":"<id>" from the client, "img":{"id":"..","w":800,"h":600} to the room.
package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
)

// Config for one server instance.
type Config struct {
	Addr string
	// Static files of the page.
	Web fs.FS
	// TURN relay: coturn's use-auth-secret. Empty URLs: STUN only.
	TurnURLs   []string
	TurnSecret string
	// How long an empty room keeps its chat. Zero: defaultKeepEmpty.
	KeepEmpty time.Duration
}

// ICEServer is handed to browsers in "welcome".
type ICEServer struct {
	URLs       []string `json:"urls"`
	Username   string   `json:"username,omitempty"`
	Credential string   `json:"credential,omitempty"`
}

const (
	maxRooms   = 200
	maxPerRoom = 30

	defaultKeepEmpty = 24 * time.Hour

	maxNameLen     = 32
	maxRoomLen     = 40
	maxSignalBytes = 64 << 10
	pingsPerWindow = 8
	pingWindow     = 3 * time.Second
	drawsPerWindow = 150 // the page sends at most 20 a second, plus the end of each stroke
	maxDrawNumbers = 256
	chatsPerWindow = 8
	maxChatLen     = 500
	readsPerWindow = 15
	chatHistory    = 1000 // kept in memory for people who join later
	chatPage       = 50   // sent on joining, and each time the reader scrolls up
)

type peer struct {
	id    int
	name  string
	live  bool
	out   chan []byte
	pings []time.Time
	draws []time.Time
	chats []time.Time
	reads []time.Time

	images    []time.Time
	uploading bool
}

type room struct {
	peers map[int]*peer
	chat  []chatMsg // consecutive N
	chatN int       // of the last message

	images     []*chatImage // oldest first
	imageBytes int

	emptySince time.Time // set while nobody is in
}

// chatMsg carries the name, since its author may be gone when it is read.
type chatMsg struct {
	T    string `json:"t"`
	N    int    `json:"n"`
	From int    `json:"from"`
	Name string `json:"name"`
	Text string `json:"text"`
	At   int64  `json:"at"` // Unix ms

	Img *chatImage `json:"img,omitempty"`
}

type hub struct {
	mu     sync.Mutex
	rooms  map[string]*room
	nextID int
	cfg    Config

	uploads    map[string]uploader // by token
	images     map[string]*chatImage
	imageBytes int
}

// Handler returns the HTTP handler: the page, /ws and /healthz.
func Handler(cfg Config) http.Handler {
	if cfg.KeepEmpty == 0 {
		cfg.KeepEmpty = defaultKeepEmpty
	}
	h := &hub{rooms: map[string]*room{}, cfg: cfg, uploads: map[string]uploader{}, images: map[string]*chatImage{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", h.serveWS)
	mux.HandleFunc("POST /img", h.postImage)
	mux.HandleFunc("GET /img/{id}", h.getImage)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	files := http.FileServerFS(cfg.Web)
	index := versionedIndex(cfg.Web)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		// /r/<room> is the same page; the script reads the room from the path.
		if r.URL.Path == "/" || strings.HasPrefix(r.URL.Path, "/r/") {
			http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(index))
			return
		}
		files.ServeHTTP(w, r)
	})
	return securityHeaders(mux)
}

// versionedIndex is index.html with a content hash on the links to the page's
// own files ("/app.js?v=1a2b..."). Reverse proxies often cache .js and .css
// for hours whatever we ask; a new address per release gets past them.
func versionedIndex(web fs.FS) []byte {
	page, err := fs.ReadFile(web, "index.html")
	if err != nil {
		log.Printf("server: %v", err)
		return nil
	}
	for _, name := range []string{"app.js", "style.css", "icon.svg"} {
		b, err := fs.ReadFile(web, name)
		if err != nil {
			continue
		}
		sum := sha256.Sum256(b)
		page = bytes.ReplaceAll(page, []byte(`"/`+name+`"`), fmt.Appendf(nil, `"/%s?v=%x"`, name, sum[:6]))
	}
	return page
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Permissions-Policy", "display-capture=(self)")
		// The page, script and style change together on each release: make
		// browsers (and proxies) check, so a stale style.css never pairs with
		// a newer page.
		w.Header().Set("Cache-Control", "no-cache")
		next.ServeHTTP(w, r)
	})
}

// Run serves until ctx ends.
func Run(ctx context.Context, cfg Config) error {
	srv := &http.Server{Addr: cfg.Addr, Handler: Handler(cfg), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		srv.Shutdown(shutdown)
	}()
	log.Printf("server: listening on %s", cfg.Addr)
	err := srv.ListenAndServe()
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}

// iceServers: STUN always; TURN with a credential valid for a day when
// configured (coturn REST API scheme: user "<expiry>:screenshare", password
// base64(HMAC-SHA1(secret, user))).
func (h *hub) iceServers() []ICEServer {
	list := []ICEServer{{URLs: []string{"stun:stun.l.google.com:19302"}}}
	if len(h.cfg.TurnURLs) > 0 && h.cfg.TurnSecret != "" {
		user := fmt.Sprintf("%d:screenshare", time.Now().Add(24*time.Hour).Unix())
		mac := hmac.New(sha1.New, []byte(h.cfg.TurnSecret))
		mac.Write([]byte(user))
		list = append(list, ICEServer{URLs: h.cfg.TurnURLs, Username: user, Credential: base64.StdEncoding.EncodeToString(mac.Sum(nil))})
	}
	return list
}

func clean(s string, max int) string {
	s = strings.TrimSpace(s)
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
	return b.String()
}

type inMsg struct {
	T      string          `json:"t"`
	Room   string          `json:"room"`
	Name   string          `json:"name"`
	On     bool            `json:"on"`
	To     int             `json:"to"`
	Data   json.RawMessage `json:"data"`
	Stream int             `json:"stream"`
	X      float64         `json:"x"`
	Y      float64         `json:"y"`
	Stroke int             `json:"stroke"`
	Pts    []float64       `json:"pts"`
	Text   string          `json:"text"`
	Img    string          `json:"img"`
	Before int             `json:"before"`
}

type peerInfo struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	Live bool   `json:"live"`
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func (h *hub) serveWS(w http.ResponseWriter, r *http.Request) {
	// Same-origin only: the page and this socket are served together. A
	// reverse proxy keeps Host, so Origin's host must match it.
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	c.SetReadLimit(maxSignalBytes)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	// First message must be a join.
	joinCtx, joinCancel := context.WithTimeout(ctx, 15*time.Second)
	_, data, err := c.Read(joinCtx)
	joinCancel()
	if err != nil {
		c.Close(websocket.StatusPolicyViolation, "join expected")
		return
	}
	var join inMsg
	if json.Unmarshal(data, &join) != nil || join.T != "join" {
		c.Close(websocket.StatusPolicyViolation, "join expected")
		return
	}
	roomName := strings.ToLower(clean(join.Room, maxRoomLen))
	name := clean(join.Name, maxNameLen)
	if roomName == "" || name == "" {
		c.Close(websocket.StatusPolicyViolation, "room and name required")
		return
	}

	p := &peer{name: name, out: make(chan []byte, 256)}
	h.mu.Lock()
	rm := h.rooms[roomName]
	if rm == nil {
		if len(h.rooms) >= maxRooms && !h.dropEmptyLocked() {
			h.mu.Unlock()
			c.Close(websocket.StatusTryAgainLater, "too many rooms")
			return
		}
		rm = &room{peers: map[int]*peer{}}
		h.rooms[roomName] = rm
	}
	if len(rm.peers) >= maxPerRoom {
		h.mu.Unlock()
		c.Close(websocket.StatusTryAgainLater, "room is full")
		return
	}
	h.nextID++
	p.id = h.nextID
	others := make([]peerInfo, 0, len(rm.peers))
	for _, o := range rm.peers {
		others = append(others, peerInfo{o.id, o.name, o.live})
	}
	chat, more := rm.chatBefore(rm.chatN + 1)
	rm.peers[p.id] = p
	token := rand.Text()
	h.uploads[token] = uploader{rm, p}
	h.broadcastLocked(rm, p.id, mustJSON(map[string]any{"t": "joined", "peer": peerInfo{p.id, p.name, false}}))
	h.mu.Unlock()
	log.Printf("server: %q joined %q as #%d", name, roomName, p.id)

	p.out <- mustJSON(map[string]any{"t": "welcome", "id": p.id, "peers": others, "ice": h.iceServers(), "chat": chat, "more": more, "upload": token})

	// Writer.
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case msg := <-p.out:
				wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
				err := c.Write(wctx, websocket.MessageText, msg)
				wcancel()
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()
	// Keepalive: proxies drop idle sockets.
	go func() {
		t := time.NewTicker(25 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				pctx, pcancel := context.WithTimeout(ctx, 10*time.Second)
				err := c.Ping(pctx)
				pcancel()
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()

	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			break
		}
		var m inMsg
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		h.handle(rm, p, m)
	}

	h.mu.Lock()
	delete(rm.peers, p.id)
	delete(h.uploads, token)
	h.broadcastLocked(rm, p.id, mustJSON(map[string]any{"t": "left", "id": p.id}))
	if len(rm.peers) == 0 {
		h.emptiedLocked(roomName, rm)
	}
	h.mu.Unlock()
	c.Close(websocket.StatusNormalClosure, "")
	log.Printf("server: #%d left %q", p.id, roomName)
}

// chatBefore copies the page of messages that ends right before number n, and
// reports whether older ones remain.
func (rm *room) chatBefore(n int) ([]chatMsg, bool) {
	end := 0
	if len(rm.chat) > 0 {
		end = min(max(n-rm.chat[0].N, 0), len(rm.chat))
	}
	start := max(end-chatPage, 0)
	return append([]chatMsg{}, rm.chat[start:end]...), start > 0
}

// emptiedLocked runs when the last person leaves: the room stays for a while,
// so that its chat survives a reload. One with no chat has nothing to keep.
func (h *hub) emptiedLocked(name string, rm *room) {
	if len(rm.chat) == 0 {
		h.dropRoomLocked(name, rm)
		return
	}
	since := time.Now()
	rm.emptySince = since
	time.AfterFunc(h.cfg.KeepEmpty, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		// Unless people came back, even if they left again since.
		if h.rooms[name] == rm && len(rm.peers) == 0 && rm.emptySince.Equal(since) {
			h.dropRoomLocked(name, rm)
		}
	})
}

// dropEmptyLocked makes space by forgetting the room empty for the longest,
// and reports whether there was one.
func (h *hub) dropEmptyLocked() bool {
	oldest := ""
	for name, rm := range h.rooms {
		if len(rm.peers) == 0 && (oldest == "" || rm.emptySince.Before(h.rooms[oldest].emptySince)) {
			oldest = name
		}
	}
	if oldest == "" {
		return false
	}
	h.dropRoomLocked(oldest, h.rooms[oldest])
	return true
}

func (h *hub) dropRoomLocked(name string, rm *room) {
	delete(h.rooms, name)
	for len(rm.images) > 0 {
		h.dropImageLocked(rm)
	}
}

func (h *hub) handle(rm *room, p *peer, m inMsg) {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch m.T {
	case "live":
		p.live = m.On
		h.broadcastLocked(rm, -1, mustJSON(map[string]any{"t": "live", "id": p.id, "on": m.On}))
	case "signal":
		to := rm.peers[m.To]
		if to == nil || len(m.Data) == 0 || !utf8.Valid(m.Data) {
			return
		}
		send(to, mustJSON(map[string]any{"t": "signal", "from": p.id, "data": m.Data}))
	case "ping":
		if !(m.X >= 0 && m.X <= 1 && m.Y >= 0 && m.Y <= 1) {
			return
		}
		if !allow(&p.pings, pingsPerWindow) {
			return
		}
		h.broadcastLocked(rm, -1, mustJSON(map[string]any{"t": "ping", "from": p.id, "stream": m.Stream, "x": m.X, "y": m.Y}))
	case "chat":
		text := clean(m.Text, maxChatLen)
		img := rm.image(m.Img)
		if (text == "" && img == nil) || !allow(&p.chats, chatsPerWindow) {
			return
		}
		rm.chatN++
		msg := chatMsg{"chat", rm.chatN, p.id, p.name, text, time.Now().UnixMilli(), img}
		if rm.chat = append(rm.chat, msg); len(rm.chat) > chatHistory {
			rm.chat = rm.chat[1:]
		}
		h.broadcastLocked(rm, -1, mustJSON(msg))
	case "history":
		if !allow(&p.reads, readsPerWindow) {
			return
		}
		chat, more := rm.chatBefore(m.Before)
		send(p, mustJSON(map[string]any{"t": "history", "chat": chat, "more": more}))
	case "draw":
		if to := rm.peers[m.Stream]; to == nil || !to.live || !validPoints(m.Pts) || !allow(&p.draws, drawsPerWindow) {
			return
		}
		h.broadcastLocked(rm, p.id, mustJSON(map[string]any{"t": "draw", "from": p.id, "stream": m.Stream, "stroke": m.Stroke, "pts": m.Pts}))
	case "clear":
		if !allow(&p.draws, drawsPerWindow) {
			return
		}
		h.broadcastLocked(rm, -1, mustJSON(map[string]any{"t": "clear", "from": p.id, "stream": m.Stream}))
	}
}

// allow counts an action in a sliding window and reports whether it fits.
func allow(times *[]time.Time, max int) bool {
	now := time.Now()
	kept := (*times)[:0]
	for _, t := range *times {
		if now.Sub(t) < pingWindow {
			kept = append(kept, t)
		}
	}
	*times = kept
	if len(kept) >= max {
		return false
	}
	*times = append(kept, now)
	return true
}

func validPoints(pts []float64) bool {
	if len(pts) < 2 || len(pts)%2 != 0 || len(pts) > maxDrawNumbers {
		return false
	}
	for _, v := range pts {
		if !(v >= 0 && v <= 1) {
			return false
		}
	}
	return true
}

// broadcastLocked sends to everyone in the room except `except`.
func (h *hub) broadcastLocked(rm *room, except int, msg []byte) {
	for id, o := range rm.peers {
		if id != except {
			send(o, msg)
		}
	}
}

// send never blocks: a peer that can't keep up loses messages rather than
// stalling the room.
func send(p *peer, msg []byte) {
	select {
	case p.out <- msg:
	default:
	}
}
