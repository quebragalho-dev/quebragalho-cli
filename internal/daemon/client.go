package daemon

import (
	"fmt"
	"net"
	"time"
)

type Client struct {
	conn net.Conn
}

func Dial(socketPath string) (*Client, error) {
	conn, err := net.DialTimeout("unix", socketPath, 5*time.Second)
	if err != nil {
		return nil, err
	}
	c := &Client{conn: conn}
	if err := c.handshake(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return c, nil
}

func NewClientConn(conn net.Conn) (*Client, error) {
	c := &Client{conn: conn}
	if err := c.handshake(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return c, nil
}

var handshakeTimeout = 10 * time.Second

func (c *Client) handshake() error {
	_ = c.conn.SetDeadline(time.Now().Add(handshakeTimeout))
	defer func() { _ = c.conn.SetDeadline(time.Time{}) }()
	if err := WriteControl(c.conn, Ctrl{Type: CtrlHello, Version: ProtoVersion}); err != nil {
		return err
	}
	reply, err := ReadControl(c.conn)
	if err != nil {
		return err
	}
	if reply.Type != CtrlHelloOK {
		return fmt.Errorf("daemon: handshake rejeitado: %s", reply.Message)
	}
	return nil
}

func (c *Client) Close() error { return c.conn.Close() }

func (c *Client) Run(session, cwd, prompt string, args []string, onLine func(string)) error {
	if err := WriteControl(c.conn, Ctrl{Type: CtrlRun, Session: session, Cwd: cwd, Prompt: prompt, Args: args}); err != nil {
		return err
	}
	return c.streamLoop(onLine)
}

func (c *Client) Attach(session string, onLine func(string)) error {
	if err := WriteControl(c.conn, Ctrl{Type: CtrlAttach, Session: session}); err != nil {
		return err
	}
	return c.streamLoop(onLine)
}

func (c *Client) streamLoop(onLine func(string)) error {
	for {
		msg, err := ReadControl(c.conn)
		if err != nil {
			return err
		}
		switch msg.Type {
		case CtrlAck:
		case CtrlData:
			if onLine != nil {
				onLine(msg.Line)
			}
		case CtrlEnd:
			if msg.Message != "" {
				return fmt.Errorf("daemon: execução interrompida: %s", msg.Message)
			}
			return nil
		case CtrlError:
			return fmt.Errorf("daemon: %s", msg.Message)
		default:
			return fmt.Errorf("daemon: mensagem inesperada %q", msg.Type)
		}
	}
}

func (c *Client) Status() (*StatusReport, error) {
	if err := WriteControl(c.conn, Ctrl{Type: CtrlStatus}); err != nil {
		return nil, err
	}
	msg, err := ReadControl(c.conn)
	if err != nil {
		return nil, err
	}
	if msg.Type == CtrlError {
		return nil, fmt.Errorf("daemon: %s", msg.Message)
	}
	if msg.Type != CtrlStatusResult || msg.Status == nil {
		return nil, fmt.Errorf("daemon: resposta de status inesperada %q", msg.Type)
	}
	return msg.Status, nil
}

func (c *Client) Shutdown() error {
	if err := WriteControl(c.conn, Ctrl{Type: CtrlShutdown}); err != nil {
		return err
	}
	msg, err := ReadControl(c.conn)
	if err != nil {
		return err
	}
	if msg.Type == CtrlError {
		return fmt.Errorf("daemon: %s", msg.Message)
	}
	return nil
}
