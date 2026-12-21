package api

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestWebSocket(t *testing.T) {
	c := setup(t, Config{})
	httpServer := httptest.NewServer(c.server)
	t.Cleanup(httpServer.Close)
	addr := "ws" + strings.TrimPrefix(httpServer.URL, "http") + apiRoot + "/ws"
	dial := func(status int, origins ...string) *websocket.Conn {
		t.Helper()
		h := http.Header{}
		for _, origin := range origins {
			h.Add("Origin", origin)
		}
		if c.cookie != nil {
			h.Set("Cookie", c.cookie.Name+"="+c.cookie.Value)
		}
		d := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
		conn, resp, err := d.DialContext(t.Context(), addr, h)
		if resp == nil {
			t.Fatalf("no handshake response: %v", err)
		}
		resp.Body.Close()
		if resp.StatusCode != status || (err == nil) != (status == http.StatusSwitchingProtocols) {
			t.Fatalf("handshake status %d, want %d: %v", resp.StatusCode, status, err)
		}
		if conn != nil {
			t.Cleanup(func() { conn.Close() })
		}
		return conn
	}
	expectClosed := func(conn *websocket.Conn) {
		t.Helper()
		if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
			t.Fatal(err)
		}
		_, _, err := conn.ReadMessage()
		var netErr net.Error
		if err == nil || (errors.As(err, &netErr) && netErr.Timeout()) {
			t.Fatalf("expected a closed socket, got %v", err)
		}
	}

	dial(401, httpServer.URL)
	c.login(t)
	dial(403)
	dial(403, "https://other.example")
	dial(403, httpServer.URL, "https://other.example")
	conn := dial(101, httpServer.URL)
	settings := c.call(t, "GET", "/settings", "", 200)
	c.call(t, "PUT", "/settings", settings.Body.String(), 200)
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var event map[string]json.RawMessage
	if err := conn.ReadJSON(&event); err != nil {
		t.Fatal(err)
	}
	var at int64
	if len(event) != 2 || string(event["type"]) != `"refresh"` || json.Unmarshal(event["at"], &at) != nil || at <= 0 {
		t.Fatal("only a refresh notification and Unix timestamp may be sent")
	}

	// The browser socket is receive-only. Sending a data frame closes just that socket.
	writer := dial(101, httpServer.URL)
	if err := writer.WriteMessage(websocket.TextMessage, []byte(`{"type":"refresh"}`)); err != nil {
		t.Fatal(err)
	}
	expectClosed(writer)
	c.call(t, "POST", "/logout", "{}", 204)
	c.server.Refresh()
	expectClosed(conn)
	dial(401, httpServer.URL)

	c.login(t)
	conn = dial(101, httpServer.URL)
	c.server.Close()
	expectClosed(conn)
	dial(503, httpServer.URL)
}
