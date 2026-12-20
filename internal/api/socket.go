package api

import (
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

type hub struct {
	mu      sync.Mutex
	clients map[chan struct{}]struct{}
	closed  bool
}

// Each subscriber holds at most one unconsumed invalidation. Readers always
// reload an authenticated snapshot, so dropping a duplicate loses no data.
func (s *Server) Refresh() {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	for ch := range s.hub.clients {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (s *Server) Close() {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	s.hub.closed = true
	for ch := range s.hub.clients {
		delete(s.hub.clients, ch)
		close(ch)
	}
}

func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	if !s.auth.sameOrigin(r) {
		failure(w, 403, "WebSocket 需要同源连接")
		return
	}
	ch := make(chan struct{}, 1)
	s.hub.mu.Lock()
	if s.hub.closed || len(s.hub.clients) >= 100 {
		s.hub.mu.Unlock()
		failure(w, 503, "连接数已达上限")
		return
	}
	s.hub.clients[ch] = struct{}{}
	s.hub.mu.Unlock()
	defer func() { s.hub.mu.Lock(); delete(s.hub.clients, ch); s.hub.mu.Unlock() }()
	upgrade := websocket.Upgrader{CheckOrigin: s.auth.sameOrigin, HandshakeTimeout: 5 * time.Second}
	c, err := upgrade.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer c.Close()
	c.SetReadLimit(256)
	_ = c.SetReadDeadline(time.Now().Add(55 * time.Second))
	c.SetPongHandler(func(string) error { return c.SetReadDeadline(time.Now().Add(55 * time.Second)) })
	done := make(chan struct{})
	go func() {
		defer close(done)
		// This is a one-way stream. Data frames from clients close it immediately.
		_, _, _ = c.NextReader()
	}()
	tick := time.NewTicker(20 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-done:
			return
		case <-tick.C:
			if !s.auth.authenticated(r) || c.WriteControl(websocket.PingMessage, nil, time.Now().Add(3*time.Second)) != nil {
				return
			}
		case _, ok := <-ch:
			if !ok || !s.auth.authenticated(r) {
				return
			}
			_ = c.SetWriteDeadline(time.Now().Add(3 * time.Second))
			if c.WriteJSON(map[string]any{"type": "refresh", "at": time.Now().Unix()}) != nil {
				return
			}
		}
	}
}
