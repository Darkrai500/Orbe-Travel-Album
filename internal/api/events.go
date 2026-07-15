package api

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sync"

	"orbe/internal/db"
)

// Hub broadcasts photo-ingested events to all connected SSE clients.
type Hub struct {
	mu      sync.Mutex
	clients map[chan string]struct{}
}

// NewHub returns an idle Hub.
func NewHub() *Hub {
	return &Hub{clients: make(map[chan string]struct{})}
}

func (h *Hub) subscribe() (ch chan string, unsub func()) {
	ch = make(chan string, 16)
	h.mu.Lock()
	h.clients[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.clients, ch)
		close(ch)
		h.mu.Unlock()
	}
}

// Publish sends a photo_added event to all connected clients. Safe for
// concurrent use.
func (h *Hub) Publish(photo *db.Photo) {
	payload, err := json.Marshal(struct {
		Type  string    `json:"type"`
		Photo *db.Photo `json:"photo"`
	}{"photo_added", photo})
	if err != nil {
		log.Printf("hub: marshal: %v", err)
		return
	}
	msg := fmt.Sprintf("data: %s\n\n", payload)

	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.clients {
		select {
		case ch <- msg:
		default: // drop for slow consumers
		}
	}
}

// handleEvents serves the GET /events SSE stream.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		http.Error(w, "events not configured", http.StatusServiceUnavailable)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")

	ch, unsub := s.hub.subscribe()
	defer unsub()

	// Initial keepalive so the client knows the connection is live.
	fmt.Fprintf(w, ": connected\n\n")
	flusher.Flush()

	for {
		select {
		case msg, ok := <-ch:
			if !ok {
				return
			}
			fmt.Fprint(w, msg)
			flusher.Flush()
		case <-r.Context().Done():
			return
		}
	}
}
