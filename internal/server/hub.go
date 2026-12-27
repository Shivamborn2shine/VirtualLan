package server

import (
	"encoding/json"
	"log"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// Event is a JSON envelope pushed over the local WebSocket hub.
type Event struct {
	Type    string `json:"type"`
	Payload any    `json:"payload"`
}

// Hub manages local WebSocket clients connected to the Control Center UI.
type Hub struct {
	mu      sync.Mutex
	clients map[*websocket.Conn]chan []byte
}

// NewHub creates a new WebSocket Hub.
func NewHub() *Hub {
	return &Hub{
		clients: make(map[*websocket.Conn]chan []byte),
	}
}

// Add registers a new WebSocket client, queues any initial messages, and starts its write pump.
func (h *Hub) Add(conn *websocket.Conn, initialMsgs ...[]byte) {
	bufSize := 64
	if len(initialMsgs) > bufSize {
		bufSize = len(initialMsgs) + 16
	}
	ch := make(chan []byte, bufSize)
	for _, msg := range initialMsgs {
		if len(msg) > 0 {
			ch <- msg
		}
	}
	h.mu.Lock()
	h.clients[conn] = ch
	h.mu.Unlock()

	go func() {
		defer func() {
			h.Remove(conn)
			_ = conn.Close()
		}()
		for msg := range ch {
			_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if err := conn.WriteMessage(websocket.TextMessage, msg); err != nil {
				return
			}
		}
	}()

	// Read loop to detect disconnects.
	go func() {
		defer func() {
			h.Remove(conn)
			_ = conn.Close()
		}()
		conn.SetReadLimit(64 * 1024)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()
}

// Remove unregisters a client and closes its send channel.
func (h *Hub) Remove(conn *websocket.Conn) {
	h.mu.Lock()
	ch, ok := h.clients[conn]
	if ok {
		delete(h.clients, conn)
		close(ch)
	}
	h.mu.Unlock()
}

// Broadcast serializes an Event and sends it non-blockingly to all connected UI clients.
func (h *Hub) Broadcast(evType string, payload any) {
	data, err := json.Marshal(Event{Type: evType, Payload: payload})
	if err != nil {
		log.Printf("[ws] marshal error: %v", err)
		return
	}
	h.mu.Lock()
	for _, ch := range h.clients {
		select {
		case ch <- data:
		default:
			// Drop oldest telemetry frame if UI tab is momentarily stalled.
		}
	}
	h.mu.Unlock()
}

// Close disconnects all clients cleanly.
func (h *Hub) Close() {
	h.mu.Lock()
	for conn, ch := range h.clients {
		delete(h.clients, conn)
		close(ch)
		_ = conn.Close()
	}
	h.mu.Unlock()
}
