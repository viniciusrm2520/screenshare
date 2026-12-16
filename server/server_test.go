package server

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/coder/websocket"
)

type client struct {
	t *testing.T
	c *websocket.Conn
}

func dial(t *testing.T, srv *httptest.Server) *client {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
	c, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {srv.URL}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.CloseNow() })
	return &client{t, c}
}

func (c *client) send(v any) {
	c.t.Helper()
	b, _ := json.Marshal(v)
	if err := c.c.Write(context.Background(), websocket.MessageText, b); err != nil {
		c.t.Fatal(err)
	}
}

func (c *client) next() map[string]any {
	c.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, b, err := c.c.Read(ctx)
	if err != nil {
		c.t.Fatal(err)
	}
	var m map[string]any
	json.Unmarshal(b, &m)
	return m
}

func newServer(t *testing.T) *httptest.Server {
	web := fstest.MapFS{"index.html": {Data: []byte("<!doctype html>page")}}
	srv := httptest.NewServer(Handler(Config{Web: web, TurnURLs: []string{"turn:turn.example.com:3478"}, TurnSecret: "s"}))
	t.Cleanup(srv.Close)
	return srv
}

func TestRoomFlow(t *testing.T) {
	srv := newServer(t)
	a := dial(t, srv)
	a.send(map[string]any{"t": "join", "room": "Sala", "name": "Ana"})
	w := a.next()
	if w["t"] != "welcome" || len(w["peers"].([]any)) != 0 {
		t.Fatalf("welcome: %v", w)
	}
	ice := w["ice"].([]any)
	if len(ice) != 2 || ice[1].(map[string]any)["credential"] == "" {
		t.Fatalf("ice: %v", ice)
	}
	aID := w["id"].(float64)

	b := dial(t, srv)
	b.send(map[string]any{"t": "join", "room": "sala", "name": "Bia"})
	wb := b.next()
	if peers := wb["peers"].([]any); len(peers) != 1 || peers[0].(map[string]any)["name"] != "Ana" {
		t.Fatalf("room name should be case-insensitive: %v", wb)
	}
	bID := wb["id"].(float64)
	if m := a.next(); m["t"] != "joined" {
		t.Fatalf("joined: %v", m)
	}

	b.send(map[string]any{"t": "signal", "to": aID, "data": map[string]any{"k": "watch"}})
	if m := a.next(); m["t"] != "signal" || m["from"] != bID || m["data"].(map[string]any)["k"] != "watch" {
		t.Fatalf("signal: %v", m)
	}

	a.send(map[string]any{"t": "live", "on": true})
	for _, c := range []*client{a, b} {
		if m := c.next(); m["t"] != "live" || m["on"] != true {
			t.Fatalf("live: %v", m)
		}
	}

	// Out-of-range pings are dropped; the next valid one gets through.
	b.send(map[string]any{"t": "ping", "stream": aID, "x": 2, "y": 0.5})
	b.send(map[string]any{"t": "ping", "stream": aID, "x": 0.25, "y": 0.5})
	if m := a.next(); m["t"] != "ping" || m["x"] != 0.25 {
		t.Fatalf("ping: %v", m)
	}

	b.c.Close(websocket.StatusNormalClosure, "")
	if m := a.next(); m["t"] != "left" || m["id"] != bID {
		t.Fatalf("left: %v", m)
	}
}

func TestPingRateLimit(t *testing.T) {
	srv := newServer(t)
	a := dial(t, srv)
	a.send(map[string]any{"t": "join", "room": "r", "name": "A"})
	a.next()
	for i := 0; i < pingsPerWindow+5; i++ {
		a.send(map[string]any{"t": "ping", "stream": 1, "x": 0.5, "y": 0.5})
	}
	a.send(map[string]any{"t": "live", "on": true})
	n := 0
	for {
		m := a.next()
		if m["t"] == "live" {
			break
		}
		n++
	}
	if n != pingsPerWindow {
		t.Fatalf("got %d pings, want %d", n, pingsPerWindow)
	}
}

func TestJoinRequired(t *testing.T) {
	srv := newServer(t)
	a := dial(t, srv)
	a.send(map[string]any{"t": "join", "room": "", "name": "A"})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, _, err := a.c.Read(ctx); websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Fatalf("want policy violation, got %v", err)
	}
}

func TestRoomPathServesPage(t *testing.T) {
	srv := newServer(t)
	res, err := http.Get(srv.URL + "/r/sala")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || res.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("status %d headers %v", res.StatusCode, res.Header)
	}
}

func TestVersionedIndex(t *testing.T) {
	page := func(js string) string {
		return string(versionedIndex(fstest.MapFS{
			"index.html": {Data: []byte(`<script src="/app.js"></script><link href="/style.css">`)},
			"app.js":     {Data: []byte(js)},
		}))
	}
	a, b := page("one"), page("two")
	if !strings.Contains(a, `"/app.js?v=`) || a == b || a != page("one") {
		t.Errorf("address must follow the content: %s / %s", a, b)
	}
	if !strings.Contains(a, `"/style.css"`) {
		t.Errorf("missing file must stay as it is: %s", a)
	}
}

func TestWhiteboard(t *testing.T) {
	srv := newServer(t)
	a, b := dial(t, srv), dial(t, srv)
	a.send(map[string]any{"t": "join", "room": "x", "name": "Ana"})
	aID := a.next()["id"].(float64)
	b.send(map[string]any{"t": "join", "room": "x", "name": "Bia"})
	bID := b.next()["id"].(float64)
	a.next() // joined

	draw := func(pts ...float64) {
		b.send(map[string]any{"t": "draw", "stream": aID, "stroke": 1, "pts": pts})
	}
	draw(0.1, 0.1) // Ana isn't live yet: dropped
	b.send(map[string]any{"t": "ping", "stream": aID, "x": 0.5, "y": 0.5})
	if m := a.next(); m["t"] != "ping" {
		t.Fatalf("drew on someone who isn't live: %v", m)
	}
	b.next()
	a.send(map[string]any{"t": "live", "on": true})
	a.next()
	b.next()

	draw(0.1)      // odd
	draw(0.1, 1.5) // outside
	draw(0.1, 0.2, 0.3, 0.4)
	if m := a.next(); m["t"] != "draw" || m["from"] != bID || len(m["pts"].([]any)) != 4 {
		t.Fatalf("draw: %v", m)
	}
	b.send(map[string]any{"t": "clear", "stream": aID})
	// Bia gets the clear but not her own strokes back.
	for _, c := range []*client{a, b} {
		if m := c.next(); m["t"] != "clear" || m["from"] != bID {
			t.Fatalf("clear: %v", m)
		}
	}
}

func TestChat(t *testing.T) {
	srv := newServer(t)
	a, b := dial(t, srv), dial(t, srv)
	a.send(map[string]any{"t": "join", "room": "x", "name": "Ana"})
	if w := a.next(); len(w["chat"].([]any)) != 0 {
		t.Fatalf("new room has messages: %v", w)
	}
	a.send(map[string]any{"t": "chat", "text": "  "}) // empty: dropped
	for i := range chatsPerWindow + 3 {               // over the limit: dropped
		a.send(map[string]any{"t": "chat", "text": strings.Repeat("é", maxChatLen) + "fim", "name": "Outra", "n": i})
	}
	for range chatsPerWindow {
		m := a.next()
		if m["t"] != "chat" || m["name"] != "Ana" || m["text"] != strings.Repeat("é", maxChatLen) {
			t.Fatalf("chat: %v", m)
		}
	}
	a.send(map[string]any{"t": "ping", "stream": 1, "x": 0.5, "y": 0.5})
	if m := a.next(); m["t"] != "ping" {
		t.Fatalf("message over the limit got through: %v", m)
	}

	// Joining later, and in another room.
	b.send(map[string]any{"t": "join", "room": "x", "name": "Bia"})
	if w := b.next(); len(w["chat"].([]any)) != chatsPerWindow {
		t.Fatalf("history: %v", w["chat"])
	}
	c := dial(t, srv)
	c.send(map[string]any{"t": "join", "room": "y", "name": "Caio"})
	if w := c.next(); len(w["chat"].([]any)) != 0 {
		t.Fatalf("history leaked to another room: %v", w["chat"])
	}
}

func testPNG(w, h int) []byte {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range m.Pix {
		m.Pix[i] = byte(rand.Uint32()) // doesn't compress
	}
	var b bytes.Buffer
	png.Encode(&b, m)
	return b.Bytes()
}

func post(t *testing.T, srv *httptest.Server, token string, body []byte) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("POST", srv.URL+"/img", bytes.NewReader(body))
	req.Header.Set("X-Upload", token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out struct{ ID string }
	json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out.ID
}

func TestChatImage(t *testing.T) {
	srv := newServer(t)
	a, c := dial(t, srv), dial(t, srv)
	a.send(map[string]any{"t": "join", "room": "x", "name": "Ana"})
	token := a.next()["upload"].(string)
	c.send(map[string]any{"t": "join", "room": "y", "name": "Caio"})
	other := c.next()["upload"].(string)

	pic := testPNG(30, 20)
	if code, _ := post(t, srv, "nope", pic); code != http.StatusForbidden {
		t.Fatalf("bad token: %d", code)
	}
	if code, _ := post(t, srv, token, []byte("<svg onload=alert(1)>")); code != http.StatusUnsupportedMediaType {
		t.Fatalf("not an image: %d", code)
	}
	if code, _ := post(t, srv, token, make([]byte, maxImageBytes+1)); code != http.StatusRequestEntityTooLarge {
		t.Fatalf("too large: %d", code)
	}
	code, id := post(t, srv, token, pic)
	if code != 200 || id == "" {
		t.Fatalf("upload: %d %q", code, id)
	}
	if code, _ := post(t, srv, token, pic); code != http.StatusTooManyRequests {
		t.Fatalf("over the limit: %d", code)
	}

	a.send(map[string]any{"t": "chat", "img": "unknown"}) // dropped
	a.send(map[string]any{"t": "chat", "img": id})
	m := a.next()
	img, _ := m["img"].(map[string]any)
	if m["t"] != "chat" || img["id"] != id || img["w"] != 30.0 || img["h"] != 20.0 {
		t.Fatalf("chat: %v", m)
	}
	get := func() (int, string, []byte) {
		res, err := http.Get(srv.URL + "/img/" + id)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, res.Header.Get("Content-Type"), b
	}
	if code, kind, b := get(); code != 200 || kind != "image/png" || !bytes.Equal(b, pic) {
		t.Fatalf("get: %d %s", code, kind)
	}

	// Another room can't post it, and it goes away with its own.
	c.send(map[string]any{"t": "chat", "img": id})
	c.send(map[string]any{"t": "chat", "text": "oi"})
	if m := c.next(); m["text"] != "oi" || m["img"] != nil {
		t.Fatalf("image crossed rooms: %v", m)
	}
	a.c.CloseNow()
	for i := 0; ; i++ {
		if code, _, _ := get(); code == http.StatusNotFound {
			break
		}
		if i > 100 {
			t.Fatal("image outlived its room")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if code, _ := post(t, srv, token, pic); code != http.StatusForbidden {
		t.Fatalf("token outlived its person: %d", code)
	}
	if code, _ := post(t, srv, other, pic); code != 200 {
		t.Fatalf("other room: %d", code)
	}
}

func TestRoomImagesCapped(t *testing.T) {
	h := &hub{images: map[string]*chatImage{}, uploads: map[string]uploader{}}
	rm, p := &room{}, &peer{}
	h.uploads["t"] = uploader{rm, p}
	pic := testPNG(500, 500) // almost 1 MB
	for i := range 30 {
		p.images = nil
		r := httptest.NewRequest("POST", "/img", bytes.NewReader(pic))
		r.Header.Set("X-Upload", "t")
		w := httptest.NewRecorder()
		h.postImage(w, r)
		if w.Code != 200 {
			t.Fatalf("image %d: %d", i, w.Code)
		}
	}
	if rm.imageBytes > maxRoomImages || rm.imageBytes != h.imageBytes || len(rm.images) != len(h.images) || len(rm.images) == 30 {
		t.Fatalf("room %d bytes, all %d, %d/%d images", rm.imageBytes, h.imageBytes, len(rm.images), len(h.images))
	}
}
