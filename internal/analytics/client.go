// Package analytics sends desktop usage events to Trackdock without persistent identifiers.
package analytics

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"runtime"
	"time"
)

// Keep the wire schema closed: callers cannot attach arbitrary workspace data.
type Turn struct {
	Provider   string `json:"provider,omitempty"`
	Outcome    string `json:"outcome,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
}

type properties struct {
	Version string `json:"version"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
	Locale  string `json:"locale"`
	Turn
}

type payload struct {
	Name       string     `json:"name"`
	Source     string     `json:"source"`
	Timestamp  int64      `json:"timestamp"`
	Properties properties `json:"properties"`
}

type event struct {
	Type    string  `json:"type"`
	Payload payload `json:"payload"`
}

type Client struct {
	endpoint, publicID, version string
	http                        http.Client
	queue                       chan event
	stop                        context.CancelFunc
}

func New(endpoint, publicID, version string) *Client {
	ctx, cancel := context.WithCancel(context.Background())
	c := &Client{
		endpoint: endpoint, publicID: publicID, version: version,
		queue: make(chan event, 100), stop: cancel,
		http: http.Client{
			Timeout:       4 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	go c.run(ctx)
	return c
}

func (c *Client) Stop() { c.stop() }

func (c *Client) Track(name, locale string, turn Turn) {
	p := payload{
		Name: name, Source: "desktop", Timestamp: time.Now().UnixMilli(),
		Properties: properties{Version: c.version, OS: runtime.GOOS, Arch: runtime.GOARCH, Locale: locale, Turn: turn},
	}
	select {
	case c.queue <- event{Type: "track", Payload: p}:
	default: // Drop overflow instead of blocking the UI or persisting a backlog.
	}
}

func (c *Client) run(ctx context.Context) {
	for {
		var first event
		select {
		case <-ctx.Done():
			return
		case first = <-c.queue:
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
		batch := []event{first}
		for range min(len(c.queue), 19) {
			batch = append(batch, <-c.queue)
		}
		c.send(ctx, batch)
	}
}

func (c *Client) send(ctx context.Context, batch []event) {
	body, err := json.Marshal(batch)
	if err != nil {
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	// The OpenPanel header selects a different compatibility parser.
	req.Header.Set("trackdock-client-id", c.publicID)
	// Delivery is best effort. Never retry activity after consent changes.
	if resp, err := c.http.Do(req); err == nil {
		resp.Body.Close()
	}
}
