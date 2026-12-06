package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
)

type NotificationHandler func(method string, params json.RawMessage, seq int64)

type Client struct {
	writeMu sync.Mutex
	writer  io.Writer

	mu      sync.Mutex
	nextID  int64
	pending map[int64]chan rpcResponse
	handler NotificationHandler

	closeOnce sync.Once
	closed    chan struct{}
	readErr   error

	notifyMu            sync.Mutex
	notifyQueue         []notification
	notifyBytes         int
	notifyReady         chan struct{}
	notifyClosed        bool
	notificationDrained chan struct{}
	receiptSeq          int64
	acceptedSeq         int64
	handledSeq          int64
	handledWait         chan struct{}
}

type notification struct {
	method string
	params json.RawMessage
	seq    int64
}

const (
	notifyQueueLimit     = 4096
	notifyQueueByteLimit = 16 << 20
)

const maxFrameBytes = notifyQueueByteLimit

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *rpcError) Error() string {
	return fmt.Sprintf("lsp error %d: %s", e.Code, e.Message)
}

type rpcResponse struct {
	Result json.RawMessage
	Err    *rpcError
}

type outgoingRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type outgoingNotification struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type outgoingReply struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result"`
}

type incomingMessage struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
	Params json.RawMessage `json:"params"`
}

func NewClient(r io.Reader, w io.Writer) *Client {
	client := &Client{
		writer:              w,
		pending:             make(map[int64]chan rpcResponse),
		closed:              make(chan struct{}),
		notifyReady:         make(chan struct{}, 1),
		notificationDrained: make(chan struct{}),
		handledWait:         make(chan struct{}),
	}
	go client.notificationLoop()
	go client.readLoop(bufio.NewReader(r))
	return client
}

func (c *Client) SetNotificationHandler(handler NotificationHandler) {
	c.mu.Lock()
	c.handler = handler
	c.mu.Unlock()
}

func (c *Client) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	select {
	case <-c.closed:
		return nil, c.readError()
	default:
	}

	c.mu.Lock()
	c.nextID++
	id := c.nextID
	ch := make(chan rpcResponse, 1)
	c.pending[id] = ch
	c.mu.Unlock()

	if err := c.write(outgoingRequest{JSONRPC: "2.0", ID: id, Method: method, Params: params}); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, err
	}

	select {
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, ctx.Err()
	case <-c.closed:
		return nil, c.readError()
	case resp := <-ch:
		if resp.Err != nil {
			return nil, resp.Err
		}
		return resp.Result, nil
	}
}

func (c *Client) Notify(_ context.Context, method string, params any) error {
	return c.write(outgoingNotification{JSONRPC: "2.0", Method: method, Params: params})
}

func (c *Client) Close() error {
	c.failPending(errors.New("lsp client closed"))
	return nil
}

func (c *Client) readLoop(reader *bufio.Reader) {
	for {
		body, err := readMessage(reader)
		if err != nil {
			c.failPending(err)
			return
		}
		seq := c.stampReceipt()
		var msg incomingMessage
		if err := json.Unmarshal(body, &msg); err != nil {
			continue
		}
		hasID := len(msg.ID) > 0 && string(msg.ID) != "null"
		switch {
		case msg.Method != "" && hasID:
			_ = c.write(outgoingReply{JSONRPC: "2.0", ID: msg.ID, Result: nil})
		case msg.Method != "":
			c.enqueueNotification(notification{method: msg.Method, params: msg.Params, seq: seq})
		case hasID:
			var id int64
			if err := json.Unmarshal(msg.ID, &id); err == nil {
				c.deliver(id, rpcResponse{Result: msg.Result, Err: msg.Error})
			}
		}
	}
}

func (c *Client) notificationLoop() {
	defer close(c.notificationDrained)
	for {
		<-c.notifyReady
		for {
			notification, ok, closed := c.dequeueNotification()
			if !ok {
				if closed {
					return
				}
				break
			}
			c.mu.Lock()
			handler := c.handler
			c.mu.Unlock()
			if handler != nil {
				handler(notification.method, notification.params, notification.seq)
			}
			c.markHandled(notification.seq)
		}
	}
}

func (c *Client) markHandled(seq int64) {
	c.notifyMu.Lock()
	if seq > c.handledSeq {
		c.handledSeq = seq
	}
	wait := c.handledWait
	c.handledWait = make(chan struct{})
	c.notifyMu.Unlock()
	if wait != nil {
		close(wait)
	}
}

func (c *Client) handledThrough() (int64, <-chan struct{}) {
	c.notifyMu.Lock()
	defer c.notifyMu.Unlock()
	return c.handledSeq, c.handledWait
}

func (c *Client) acceptedNotificationSeq() int64 {
	c.notifyMu.Lock()
	defer c.notifyMu.Unlock()
	return c.acceptedSeq
}

func (c *Client) notificationsDone() <-chan struct{} {
	return c.notificationDrained
}

func (c *Client) enqueueNotification(item notification) {
	c.notifyMu.Lock()
	if c.notifyClosed {
		c.notifyMu.Unlock()
		return
	}
	itemBytes := len(item.method) + len(item.params)
	if len(c.notifyQueue) >= notifyQueueLimit || itemBytes > notifyQueueByteLimit-c.notifyBytes {
		c.notifyMu.Unlock()
		c.failPending(fmt.Errorf(
			"lsp client: notification backlog exceeded %d messages or %d bytes",
			notifyQueueLimit,
			notifyQueueByteLimit,
		))
		return
	}
	c.notifyQueue = append(c.notifyQueue, item)
	c.notifyBytes += itemBytes
	c.acceptedSeq = item.seq
	c.notifyMu.Unlock()

	select {
	case c.notifyReady <- struct{}{}:
	default:
	}
}

func (c *Client) stampReceipt() int64 {
	c.notifyMu.Lock()
	defer c.notifyMu.Unlock()
	c.receiptSeq++
	return c.receiptSeq
}

func (c *Client) ReceiptSeq() int64 {
	c.notifyMu.Lock()
	defer c.notifyMu.Unlock()
	return c.receiptSeq
}

func (c *Client) dequeueNotification() (notification, bool, bool) {
	c.notifyMu.Lock()
	defer c.notifyMu.Unlock()
	if len(c.notifyQueue) == 0 {
		return notification{}, false, c.notifyClosed
	}
	item := c.notifyQueue[0]
	c.notifyBytes -= len(item.method) + len(item.params)
	c.notifyQueue[0] = notification{}
	c.notifyQueue = c.notifyQueue[1:]
	if len(c.notifyQueue) == 0 {
		c.notifyQueue = nil
	}
	return item, true, false
}

func (c *Client) deliver(id int64, resp rpcResponse) {
	c.mu.Lock()
	ch, ok := c.pending[id]
	if ok {
		delete(c.pending, id)
	}
	c.mu.Unlock()
	if ok {
		ch <- resp
	}
}

func (c *Client) failPending(err error) {
	c.closeOnce.Do(func() {
		c.mu.Lock()
		c.readErr = err
		pending := c.pending
		c.pending = make(map[int64]chan rpcResponse)
		c.mu.Unlock()
		for _, ch := range pending {
			ch <- rpcResponse{Err: &rpcError{Code: -1, Message: err.Error()}}
		}
		close(c.closed)
		c.closeNotifications()
	})
}

func (c *Client) closeNotifications() {
	c.notifyMu.Lock()
	c.notifyClosed = true
	c.notifyMu.Unlock()
	select {
	case c.notifyReady <- struct{}{}:
	default:
	}
}

func (c *Client) readError() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.readErr != nil {
		return c.readErr
	}
	return errors.New("lsp client closed")
}

func (c *Client) IsClosed() bool {
	select {
	case <-c.closed:
		return true
	default:
		return false
	}
}

func (c *Client) write(payload any) error {
	select {
	case <-c.closed:
		return c.readError()
	default:
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return writeMessage(c.writer, payload)
}

func writeMessage(w io.Writer, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "Content-Length: %d\r\n\r\n", len(data)); err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

func readMessage(reader *bufio.Reader) ([]byte, error) {
	contentLength := -1
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return nil, err
		}
		trimmed := strings.TrimRight(line, "\r\n")
		if trimmed == "" {
			break
		}
		name, value, ok := strings.Cut(trimmed, ":")
		if !ok {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(name), "Content-Length") {
			n, err := strconv.Atoi(strings.TrimSpace(value))
			if err != nil || n < 0 {
				return nil, fmt.Errorf("invalid Content-Length %q", value)
			}
			contentLength = n
		}
	}
	if contentLength < 0 {
		return nil, errors.New("message missing Content-Length header")
	}
	if contentLength > maxFrameBytes {
		return nil, fmt.Errorf("lsp frame of %d bytes exceeds the %d byte limit", contentLength, maxFrameBytes)
	}
	body := make([]byte, contentLength)
	if _, err := io.ReadFull(reader, body); err != nil {
		return nil, err
	}
	return body, nil
}
