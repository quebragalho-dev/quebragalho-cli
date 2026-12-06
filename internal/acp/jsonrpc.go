// The protocol shapes (method names, message fields) are derived solely from the
// public, Apache-licensed ACP specification at agentclientprotocol.com and the
// agentclientprotocol/agent-client-protocol repository (schema/v1). All logic
// here is written originally against QG's own interfaces.
package acp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
)

const (
	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternalError  = -32603
)

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *rpcError) Error() string {
	if e == nil {
		return "<nil rpc error>"
	}
	return fmt.Sprintf("jsonrpc error %d: %s", e.Code, e.Message)
}

func RPCError(code int, message string) error {
	return &rpcError{Code: code, Message: message}
}

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

func (m rpcMessage) isResponse() bool { return m.Method == "" && len(m.ID) > 0 }
func (m rpcMessage) isRequest() bool  { return m.Method != "" && len(m.ID) > 0 }
func (m rpcMessage) isNotify() bool   { return m.Method != "" && len(m.ID) == 0 }

type HandlerFunc func(ctx context.Context, params json.RawMessage) (any, error)

type NotifyFunc func(ctx context.Context, params json.RawMessage)

type Conn struct {
	rawReader    io.Reader
	readerCloser io.Closer
	w            io.Writer

	writeMu sync.Mutex

	handlers    map[string]HandlerFunc
	notifiers   map[string]NotifyFunc
	notifyMu    sync.Mutex
	notifyTails map[string]chan struct{}

	mu      sync.Mutex
	nextID  int64
	pending map[int64]chan rpcMessage
	closed  bool

	wg sync.WaitGroup
}

func NewConn(r io.Reader, w io.Writer) *Conn {
	return &Conn{
		rawReader:   r,
		w:           w,
		handlers:    make(map[string]HandlerFunc),
		notifiers:   make(map[string]NotifyFunc),
		notifyTails: make(map[string]chan struct{}),
		pending:     make(map[int64]chan rpcMessage),
	}
}

func NewOwnedConn(r io.Reader, w io.Writer) *Conn {
	c := NewConn(r, w)
	c.readerCloser, _ = r.(io.Closer)
	return c
}

func (c *Conn) Handle(method string, fn HandlerFunc) { c.handlers[method] = fn }

func (c *Conn) HandleNotify(method string, fn NotifyFunc) { c.notifiers[method] = fn }

func (c *Conn) Serve(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer func() {
		cancel()
		c.wg.Wait()
	}()

	interruptible := newInterruptibleReader(ctx, c.rawReader, c.readerCloser)
	reader := bufio.NewReader(interruptible)

	for {
		before := interruptible.generation()
		line, err := reader.ReadBytes('\n')
		interrupted := interruptible.generation() != before

		if len(bytes.TrimSpace(line)) > 0 {
			c.handleLine(ctx, line)
		}
		if err != nil {
			c.failAllPending(err)
			if errors.Is(err, io.EOF) || interrupted {
				return nil
			}
			return err
		}
	}
}

type interruptibleReader struct {
	inner  io.Reader
	closer io.Closer
	ctx    context.Context

	closeOnce sync.Once
	gen       atomic.Int64
}

func newInterruptibleReader(ctx context.Context, inner io.Reader, closer io.Closer) *interruptibleReader {
	return &interruptibleReader{inner: inner, closer: closer, ctx: ctx}
}

func (r *interruptibleReader) generation() int64 { return r.gen.Load() }

type interruptibleReadResult struct {
	n   int
	err error
}

type interruptibleReadDecision struct {
	once sync.Once
}

func (d *interruptibleReadDecision) complete() { d.once.Do(func() {}) }

func (d *interruptibleReadDecision) interrupt() (claimed bool) {
	d.once.Do(func() { claimed = true })
	return claimed
}

func (r *interruptibleReader) readInner(p []byte, decision *interruptibleReadDecision) (res interruptibleReadResult) {
	defer func() {
		if recovered := recover(); recovered != nil {
			res = interruptibleReadResult{err: fmt.Errorf("acp: reader panicked: %v", recovered)}
		}
		decision.complete()
	}()
	res.n, res.err = r.inner.Read(p)
	return res
}

func (r *interruptibleReader) Read(p []byte) (int, error) {
	resultCh := make(chan interruptibleReadResult, 1)
	var decision interruptibleReadDecision
	go func() {
		resultCh <- r.readInner(p, &decision)
	}()
	select {
	case res := <-resultCh:
		return res.n, res.err
	case <-r.ctx.Done():
		if decision.interrupt() {
			r.gen.Add(1)
			if r.closer != nil {
				r.closeOnce.Do(func() { _ = r.closer.Close() })
			}
		}
		res := <-resultCh
		return res.n, res.err
	}
}

func (c *Conn) handleLine(ctx context.Context, line []byte) {
	var msg rpcMessage
	if err := json.Unmarshal(bytes.TrimSpace(line), &msg); err != nil {
		c.writeError(json.RawMessage("null"), &rpcError{Code: codeParseError, Message: "parse error"})
		return
	}
	if msg.JSONRPC != "" && msg.JSONRPC != "2.0" {
		if len(msg.ID) > 0 {
			c.writeError(msg.ID, &rpcError{Code: codeInvalidRequest, Message: "unsupported jsonrpc version"})
		}
		return
	}
	switch {
	case msg.isResponse():
		c.deliver(msg)
	case msg.isRequest():
		c.wg.Add(1)
		go func(m rpcMessage) {
			defer c.wg.Done()
			c.dispatchRequest(ctx, m)
		}(msg)
	case msg.isNotify():
		if fn := c.notifiers[msg.Method]; fn != nil {
			c.dispatchNotification(ctx, msg, fn)
		}
	default:
		if len(msg.ID) > 0 {
			c.writeError(msg.ID, &rpcError{Code: codeInvalidRequest, Message: "invalid request"})
		}
	}
}

func (c *Conn) dispatchNotification(ctx context.Context, msg rpcMessage, fn NotifyFunc) {
	c.notifyMu.Lock()
	previous := c.notifyTails[msg.Method]
	done := make(chan struct{})
	c.notifyTails[msg.Method] = done
	c.notifyMu.Unlock()

	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		defer func() {
			close(done)
			c.notifyMu.Lock()
			if c.notifyTails[msg.Method] == done {
				delete(c.notifyTails, msg.Method)
			}
			c.notifyMu.Unlock()
		}()
		if previous != nil {
			<-previous
		}
		fn(ctx, msg.Params)
	}()
}

func (c *Conn) dispatchRequest(ctx context.Context, msg rpcMessage) {
	fn := c.handlers[msg.Method]
	if fn == nil {
		c.writeError(msg.ID, &rpcError{Code: codeMethodNotFound, Message: "method not found: " + msg.Method})
		return
	}
	result, err := fn(ctx, msg.Params)
	if err != nil {
		var re *rpcError
		if errors.As(err, &re) {
			c.writeError(msg.ID, re)
		} else {
			c.writeError(msg.ID, &rpcError{Code: codeInternalError, Message: err.Error()})
		}
		return
	}
	c.writeResult(msg.ID, result)
}

func (c *Conn) Call(ctx context.Context, method string, params any, result any) error {
	raw, err := marshalParams(params)
	if err != nil {
		return err
	}

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return errors.New("acp: connection closed")
	}
	c.nextID++
	id := c.nextID
	ch := make(chan rpcMessage, 1)
	c.pending[id] = ch
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}()

	idRaw, _ := json.Marshal(id)
	if err := c.write(rpcMessage{JSONRPC: "2.0", ID: idRaw, Method: method, Params: raw}); err != nil {
		return err
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case resp := <-ch:
		if resp.Error != nil {
			return resp.Error
		}
		if result != nil && len(resp.Result) > 0 {
			return json.Unmarshal(resp.Result, result)
		}
		return nil
	}
}

func (c *Conn) Notify(method string, params any) error {
	raw, err := marshalParams(params)
	if err != nil {
		return err
	}
	return c.write(rpcMessage{JSONRPC: "2.0", Method: method, Params: raw})
}

func (c *Conn) deliver(msg rpcMessage) {
	var id int64
	if err := json.Unmarshal(msg.ID, &id); err != nil {
		return
	}
	c.mu.Lock()
	ch := c.pending[id]
	delete(c.pending, id)
	c.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case ch <- msg:
	default:
	}
}

func (c *Conn) failAllPending(err error) {
	c.mu.Lock()
	c.closed = true
	pending := c.pending
	c.pending = make(map[int64]chan rpcMessage)
	c.mu.Unlock()
	for _, ch := range pending {
		select {
		case ch <- rpcMessage{Error: &rpcError{Code: codeInternalError, Message: err.Error()}}:
		default:
		}
	}
}

func (c *Conn) writeResult(id json.RawMessage, result any) {
	raw, err := json.Marshal(result)
	if err != nil {
		c.writeError(id, &rpcError{Code: codeInternalError, Message: err.Error()})
		return
	}
	_ = c.write(rpcMessage{JSONRPC: "2.0", ID: id, Result: raw})
}

func (c *Conn) writeError(id json.RawMessage, e *rpcError) {
	_ = c.write(rpcMessage{JSONRPC: "2.0", ID: id, Error: e})
}

func (c *Conn) write(msg rpcMessage) error {
	msg.JSONRPC = "2.0"
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if _, err := c.w.Write(append(data, '\n')); err != nil {
		return err
	}
	return nil
}

func marshalParams(params any) (json.RawMessage, error) {
	if params == nil {
		return nil, nil
	}
	if raw, ok := params.(json.RawMessage); ok {
		return raw, nil
	}
	return json.Marshal(params)
}
