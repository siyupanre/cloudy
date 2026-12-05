package unlock

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
)

// cdp is a connection to a browser's DevTools: commands with their replies,
// and the events it sends, to every listener.
type cdp struct {
	ws *wsConn

	mu        sync.Mutex
	next      int64
	pending   map[int64]chan cdpReply
	listeners map[int]func(method string, params json.RawMessage, session string)
	nextL     int
	closed    error
	done      chan struct{}
}

type cdpReply struct {
	result json.RawMessage
	err    error
}

type cdpMessage struct {
	ID        int64           `json:"id,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Error     *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func newCDP(ws *wsConn) *cdp {
	c := &cdp{
		ws:        ws,
		pending:   map[int64]chan cdpReply{},
		listeners: map[int]func(string, json.RawMessage, string){},
		done:      make(chan struct{}),
	}
	go c.read()
	return c
}

func (c *cdp) read() {
	for {
		b, err := c.ws.readMessage()
		if err != nil {
			c.fail(fmt.Errorf("browser connection closed: %w", err))
			return
		}
		var m cdpMessage
		if json.Unmarshal(b, &m) != nil {
			continue
		}
		if m.ID != 0 {
			c.mu.Lock()
			ch := c.pending[m.ID]
			delete(c.pending, m.ID)
			c.mu.Unlock()
			if ch != nil {
				r := cdpReply{result: m.Result}
				if m.Error != nil {
					r.err = errors.New(m.Error.Message)
				}
				ch <- r
			}
			continue
		}
		if m.Method != "" {
			c.mu.Lock()
			ls := make([]func(string, json.RawMessage, string), 0, len(c.listeners))
			for _, l := range c.listeners {
				ls = append(ls, l)
			}
			c.mu.Unlock()
			// Listeners must not wait on a command: this goroutine reads
			// its reply.
			for _, l := range ls {
				l(m.Method, m.Params, m.SessionID)
			}
		}
	}
}

func (c *cdp) fail(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed != nil {
		return
	}
	c.closed = err
	for id, ch := range c.pending {
		ch <- cdpReply{err: err}
		delete(c.pending, id)
	}
	close(c.done)
}

// on adds a listener of every event, and returns what removes it.
func (c *cdp) on(l func(method string, params json.RawMessage, session string)) func() {
	c.mu.Lock()
	defer c.mu.Unlock()
	id := c.nextL
	c.nextL++
	c.listeners[id] = l
	return func() {
		c.mu.Lock()
		delete(c.listeners, id)
		c.mu.Unlock()
	}
}

// call sends a command and waits for its reply; out, if not nil, takes the
// result.
func (c *cdp) call(ctx context.Context, session, method string, params any, out any) error {
	c.mu.Lock()
	if c.closed != nil {
		c.mu.Unlock()
		return c.closed
	}
	c.next++
	id := c.next
	ch := make(chan cdpReply, 1)
	c.pending[id] = ch
	c.mu.Unlock()

	msg := map[string]any{"id": id, "method": method}
	if params != nil {
		msg["params"] = params
	}
	if session != "" {
		msg["sessionId"] = session
	}
	b, err := json.Marshal(msg)
	if err == nil {
		err = c.ws.writeText(b)
	}
	if err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return err
	}
	select {
	case r := <-ch:
		if r.err != nil {
			return fmt.Errorf("%s: %w", method, r.err)
		}
		if out != nil && len(r.result) > 0 {
			return json.Unmarshal(r.result, out)
		}
		return nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return ctx.Err()
	}
}

func (c *cdp) close() { c.ws.close() }
