package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
)

type cdpEvent struct {
	SessionID string
	Method    string
	Params    json.RawMessage
}

type cdpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *cdpError) Error() string { return e.Message }

type cdpWireMessage struct {
	ID        int             `json:"id,omitempty"`
	Method    string          `json:"method,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *cdpError       `json:"error,omitempty"`
}

type cdpCallResult struct {
	result json.RawMessage
	err    error
}

// cdpConnection is the portion of the CDP transport used by the browser
// runtime. Tests substitute a fake instead of opening a websocket.
type cdpConnection interface {
	call(ctx context.Context, sessionID, method string, params any, out any) error
	closeWithError(err error)
	Close()
}

// cdpConn multiplexes flattened browser/target sessions over one DevTools
// websocket. It is intentionally internal: model-facing tools never see raw CDP.
type cdpConn struct {
	ws      *websocketConn
	onEvent func(cdpEvent)

	next    atomic.Int64
	done    chan struct{}
	closeDo sync.Once

	mu      sync.Mutex
	pending map[int]chan cdpCallResult
	err     error
}

func connectCDP(ctx context.Context, websocketURL string, onEvent func(cdpEvent)) (*cdpConn, error) {
	ws, err := dialWebsocket(ctx, websocketURL)
	if err != nil {
		return nil, err
	}
	c := &cdpConn{ws: ws, onEvent: onEvent, done: make(chan struct{}), pending: map[int]chan cdpCallResult{}}
	go c.readLoop()
	return c, nil
}

func (c *cdpConn) failure() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return c.err
	}
	return fmt.Errorf("DevTools connection is closed")
}

func (c *cdpConn) call(ctx context.Context, sessionID, method string, params any, out any) error {
	id := int(c.next.Add(1))
	response := make(chan cdpCallResult, 1)
	c.mu.Lock()
	select {
	case <-c.done:
		err := c.err
		c.mu.Unlock()
		if err == nil {
			err = fmt.Errorf("DevTools connection is closed")
		}
		return err
	default:
	}
	c.pending[id] = response
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}()

	payload := struct {
		ID        int    `json:"id"`
		Method    string `json:"method"`
		Params    any    `json:"params,omitempty"`
		SessionID string `json:"sessionId,omitempty"`
	}{ID: id, Method: method, Params: params, SessionID: sessionID}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if err := c.ws.writeText(raw); err != nil {
		return err
	}
	select {
	case result := <-response:
		if result.err != nil {
			return result.err
		}
		if out != nil && len(result.result) > 0 {
			if err := json.Unmarshal(result.result, out); err != nil {
				return fmt.Errorf("decode %s result: %w", method, err)
			}
		}
		return nil
	case <-c.done:
		return c.failure()
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *cdpConn) readLoop() {
	for {
		raw, err := c.ws.readMessage()
		if err != nil {
			c.closeWithError(err)
			return
		}
		var message cdpWireMessage
		if err := json.Unmarshal(raw, &message); err != nil {
			c.closeWithError(fmt.Errorf("invalid DevTools message: %w", err))
			return
		}
		if message.ID != 0 {
			result := cdpCallResult{result: message.Result}
			if message.Error != nil {
				result.err = message.Error
			}
			c.mu.Lock()
			ch := c.pending[message.ID]
			c.mu.Unlock()
			if ch != nil {
				select {
				case ch <- result:
				default:
				}
			}
			continue
		}
		if message.Method != "" && c.onEvent != nil {
			c.onEvent(cdpEvent{SessionID: message.SessionID, Method: message.Method, Params: message.Params})
		}
	}
}

func (c *cdpConn) closeWithError(err error) {
	if err == nil {
		err = fmt.Errorf("DevTools connection closed")
	}
	c.closeDo.Do(func() {
		c.mu.Lock()
		c.err = err
		pending := make([]chan cdpCallResult, 0, len(c.pending))
		for _, ch := range c.pending {
			pending = append(pending, ch)
		}
		close(c.done)
		c.mu.Unlock()
		_ = c.ws.Close()
		for _, ch := range pending {
			select {
			case ch <- cdpCallResult{err: err}:
			default:
			}
		}
	})
}

func (c *cdpConn) Close() {
	c.closeWithError(fmt.Errorf("DevTools connection closed"))
}
