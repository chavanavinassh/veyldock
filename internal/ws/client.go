package ws

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"github.com/dml-labs/veyldock/internal/netutil"
)

const (
	writeWait  = 10 * time.Second
	pongWait   = 60 * time.Second
	pingPeriod = (pongWait * 9) / 10
	maxMsgSize = 1024
)

// SubscribeAuthorizer checks whether a WebSocket connection is permitted to
// subscribe to mailboxAddr.
type SubscribeAuthorizer func(ctx context.Context, mailboxAddr string) bool

// ServeOptions configures WebSocket origin validation and per-mailbox authorization.
type ServeOptions struct {
	AllowedOrigins []string
	Authorize      SubscribeAuthorizer
}

// Client is a single WebSocket connection managed by the Hub.
type Client struct {
	hub       *Hub
	conn      *websocket.Conn
	send      chan ServerMessage
	authorize SubscribeAuthorizer
}

// ServeWS upgrades an HTTP request to a WebSocket and begins pumping messages.
func ServeWS(hub *Hub, w http.ResponseWriter, r *http.Request, opts ServeOptions) {
	upgrader := websocket.Upgrader{
		ReadBufferSize:  1024,
		WriteBufferSize: 1024,
		CheckOrigin: func(req *http.Request) bool {
			return netutil.IsOriginAllowed(req, opts.AllowedOrigins)
		},
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		slog.Error("ws: upgrade failed", "error", err)
		return
	}
	c := &Client{
		hub:       hub,
		conn:      conn,
		send:      make(chan ServerMessage, 64),
		authorize: opts.Authorize,
	}
	hub.Register(c)
	go c.writePump()
	go c.readPump()
}

// readPump listens for messages from the browser (subscription requests).
func (c *Client) readPump() {
	defer func() {
		c.hub.Unregister(c)
		c.conn.Close()
	}()
	c.conn.SetReadLimit(maxMsgSize)
	_ = c.conn.SetReadDeadline(time.Now().Add(pongWait))
	c.conn.SetPongHandler(func(string) error {
		_ = c.conn.SetReadDeadline(time.Now().Add(pongWait))
		return nil
	})
	for {
		_, raw, err := c.conn.ReadMessage()
		if err != nil {
			break
		}
		var msg ClientMessage
		if err := json.Unmarshal(raw, &msg); err != nil {
			continue
		}
		switch msg.Type {
		case "subscribe":
			mailbox := strings.ToLower(strings.TrimSpace(msg.Mailbox))
			if mailbox == "" {
				continue
			}
			if c.authorize != nil && !c.authorize(context.Background(), mailbox) {
				c.trySend(ServerMessage{Type: EventError, Mailbox: mailbox, Error: "unauthorized mailbox subscription"})
				continue
			}
			c.hub.Subscribe(c, mailbox)
			c.trySend(ServerMessage{Type: EventSubscribed, Mailbox: mailbox})
		case "ping":
			c.trySend(ServerMessage{Type: EventHeartbeat})
		}
	}
}

func (c *Client) trySend(msg ServerMessage) {
	select {
	case c.send <- msg:
	default:
	}
}

// writePump forwards queued server messages over the WebSocket.
func (c *Client) writePump() {
	ticker := time.NewTicker(pingPeriod)
	defer func() {
		ticker.Stop()
		c.conn.Close()
	}()
	for {
		select {
		case msg, ok := <-c.send:
			_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if !ok {
				_ = c.conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			data, err := json.Marshal(msg)
			if err != nil {
				slog.Error("ws: marshal error", "error", err)
				continue
			}
			if err := c.conn.WriteMessage(websocket.TextMessage, data); err != nil {
				return
			}
		case <-ticker.C:
			_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}
