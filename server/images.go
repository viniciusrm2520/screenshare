package server

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"time"

	_ "golang.org/x/image/webp"
)

// Chat images. They travel over plain HTTP, so that a big one never holds up
// the signaling on the WebSocket:
//
//	POST /img  X-Upload: <token from "welcome">, the file as body  ->  {"id":"..."}
//	GET  /img/<id>
//
// The sender then refers to the id in a "chat" message. Like the messages,
// images live in memory only and go away with the room.

const (
	maxImageBytes   = 1 << 20 // the page shrinks to this; plain nginx's default body limit too
	maxImageSide    = 4096
	maxRoomImages   = 20 << 20 // bytes; past it, the room's oldest images go
	maxAllImages    = 256 << 20
	imagesPerWindow = 3
)

type chatImage struct {
	ID   string `json:"id"`
	W    int    `json:"w"`
	H    int    `json:"h"`
	kind string
	data []byte
}

type uploader struct {
	rm *room
	p  *peer
}

func (h *hub) postImage(w http.ResponseWriter, r *http.Request) {
	token := r.Header.Get("X-Upload")
	h.mu.Lock()
	up, ok := h.uploads[token]
	allowed := ok && !up.p.uploading && allow(&up.p.images, imagesPerWindow)
	if allowed {
		up.p.uploading = true // one at a time: bounds what is held while reading
	}
	h.mu.Unlock()
	if !ok {
		http.Error(w, "not in a room", http.StatusForbidden)
		return
	}
	if !allowed {
		http.Error(w, "too many images", http.StatusTooManyRequests)
		return
	}
	defer func() {
		h.mu.Lock()
		up.p.uploading = false
		h.mu.Unlock()
	}()

	http.NewResponseController(w).SetReadDeadline(time.Now().Add(time.Minute))
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxImageBytes))
	if err != nil {
		http.Error(w, "image too large", http.StatusRequestEntityTooLarge)
		return
	}
	// The format comes from the bytes, never from what the client says.
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxImageSide || cfg.Height > maxImageSide {
		http.Error(w, "not a supported image", http.StatusUnsupportedMediaType)
		return
	}
	img := &chatImage{ID: rand.Text(), W: cfg.Width, H: cfg.Height, kind: "image/" + format, data: data}

	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.uploads[token]; !ok { // left meanwhile
		http.Error(w, "not in a room", http.StatusForbidden)
		return
	}
	for len(up.rm.images) > 0 && up.rm.imageBytes+len(data) > maxRoomImages {
		h.dropImageLocked(up.rm)
	}
	for h.imageBytes+len(data) > maxAllImages && h.dropEmptyLocked() {
	}
	if h.imageBytes+len(data) > maxAllImages {
		http.Error(w, "server is full of images", http.StatusInsufficientStorage)
		return
	}
	up.rm.images = append(up.rm.images, img)
	up.rm.imageBytes += len(data)
	h.imageBytes += len(data)
	h.images[img.ID] = img
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"id": img.ID})
}

// dropImageLocked forgets the room's oldest image.
func (h *hub) dropImageLocked(rm *room) {
	img := rm.images[0]
	rm.images = rm.images[1:]
	rm.imageBytes -= len(img.data)
	h.imageBytes -= len(img.data)
	delete(h.images, img.ID)
}

// image finds an image sent to this room, nil when there is none.
func (rm *room) image(id string) *chatImage {
	for _, img := range rm.images {
		if img.ID == id {
			return img
		}
	}
	return nil
}

// getImage needs no token: the id is random and only the room is told it.
func (h *hub) getImage(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	img := h.images[r.PathValue("id")]
	h.mu.Unlock()
	if img == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", img.kind)
	w.Header().Set("Content-Security-Policy", "default-src 'none'")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(img.data))
}
