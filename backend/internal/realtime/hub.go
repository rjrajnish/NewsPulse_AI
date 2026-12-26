// Package realtime delivers alerts to browsers over WebSocket.
package realtime

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"

	"github.com/rjrajnish/newspulse-ai/backend/internal/httpapi"
)

// Channel is the Redis Pub/Sub channel for trend events.
const Channel = "alerts"

const (
	ticketTTL  = 30 * time.Second
	pingEvery  = 25 * time.Second
	sendBuffer = 32
)

// Hub forwards every message on the alerts channel to the clients of this API instance.
type Hub struct {
	rdb     *redis.Client
	origins []string
	mu      sync.Mutex
	clients map[chan []byte]struct{}
	closed  bool
}

func NewHub(rdb *redis.Client, allowedOrigins []string) *Hub {
	h := &Hub{rdb: rdb, clients: map[chan []byte]struct{}{}}
	for _, o := range allowedOrigins {
		if u, err := url.Parse(o); err == nil && u.Host != "" {
			h.origins = append(h.origins, u.Host)
		}
	}
	return h
}

func (h *Hub) Register(g httpapi.Groups) {
	g.Editor.POST("/ws-ticket", h.ticket)
	g.Root.GET("/ws", h.serve)
}

// Run blocks until ctx ends, then disconnects every client. go-redis resubscribes after an outage.
func (h *Hub) Run(ctx context.Context) {
	sub := h.rdb.Subscribe(ctx, Channel)
	defer sub.Close()
	defer h.closeAll()
	ch := sub.Channel()
	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-ch:
			if !ok {
				return
			}
			h.broadcast([]byte(msg.Payload))
		}
	}
}

func (h *Hub) broadcast(msg []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		select {
		case c <- msg:
		default: // Too slow. It reconnects and catches up through /alerts?after_id=.
			delete(h.clients, c)
			close(c)
		}
	}
}

func (h *Hub) add() (chan []byte, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, false
	}
	c := make(chan []byte, sendBuffer)
	h.clients[c] = struct{}{}
	return c, true
}

func (h *Hub) remove(c chan []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.clients[c]; ok {
		delete(h.clients, c)
		close(c)
	}
}

func (h *Hub) closeAll() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for c := range h.clients {
		delete(h.clients, c)
		close(c)
	}
}

func (h *Hub) ticket(c *gin.Context) {
	t := rand.Text()
	if err := h.rdb.Set(c, "ws:ticket:"+t, httpapi.CurrentUser(c).ID, ticketTTL).Err(); err != nil {
		httpapi.Fail(c, fmt.Errorf("save ticket: %w", err))
		return
	}
	c.JSON(http.StatusOK, gin.H{"ticket": t, "expires_in": int(ticketTTL.Seconds())})
}

func (h *Hub) serve(c *gin.Context) {
	val, err := h.rdb.GetDel(c, "ws:ticket:"+c.Query("ticket")).Result() // Works once.
	if errors.Is(err, redis.Nil) {
		httpapi.Fail(c, httpapi.Unauthorized("The ticket is invalid or has expired."))
		return
	}
	if err != nil {
		httpapi.Fail(c, fmt.Errorf("read ticket: %w", err))
		return
	}
	userID, _ := strconv.ParseInt(val, 10, 64)
	conn, err := websocket.Accept(c.Writer, c.Request, &websocket.AcceptOptions{OriginPatterns: h.origins})
	if err != nil {
		slog.Warn("websocket rejected", "user_id", userID, "error", err)
		return
	}
	defer conn.CloseNow()
	msgs, ok := h.add()
	if !ok {
		_ = conn.Close(websocket.StatusGoingAway, "shutting down")
		return
	}
	defer h.remove(msgs)
	ctx := conn.CloseRead(c.Request.Context()) // Clients only listen.
	ping := time.NewTicker(pingEvery)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-msgs:
			if !ok {
				_ = conn.Close(websocket.StatusGoingAway, "reconnect")
				return
			}
			if err := withTimeout(ctx, func(ctx context.Context) error { return conn.Write(ctx, websocket.MessageText, msg) }); err != nil {
				return
			}
		case <-ping.C:
			if err := withTimeout(ctx, conn.Ping); err != nil {
				return
			}
		}
	}
}

func withTimeout(ctx context.Context, fn func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return fn(ctx)
}
