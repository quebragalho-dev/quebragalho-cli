package daemon

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

const (
	ProtoVersion    = 1
	MaxFrameSize    = 1 << 20
	frameHeaderSize = 5
)

type FrameKind uint8

const (
	KindData FrameKind = 0
	KindCtrl FrameKind = 1
)

var ErrFrameTooLarge = errors.New("daemon: o quadro de controle excede o tamanho máximo")

var ErrUnknownFrameKind = errors.New("daemon: tipo de quadro de controle desconhecido")

func WriteFrame(w io.Writer, kind FrameKind, payload []byte) error {
	if len(payload) > MaxFrameSize {
		return fmt.Errorf("%w (%d > %d)", ErrFrameTooLarge, len(payload), MaxFrameSize)
	}
	header := make([]byte, frameHeaderSize)
	binary.BigEndian.PutUint32(header[:4], uint32(len(payload)))
	header[4] = byte(kind)
	if _, err := w.Write(header); err != nil {
		return err
	}
	if len(payload) == 0 {
		return nil
	}
	_, err := w.Write(payload)
	return err
}

func ReadFrame(r io.Reader) (FrameKind, []byte, error) {
	header := make([]byte, frameHeaderSize)
	if _, err := io.ReadFull(r, header); err != nil {
		return 0, nil, err
	}
	length := binary.BigEndian.Uint32(header[:4])
	if length > MaxFrameSize {
		return 0, nil, fmt.Errorf("%w (%d > %d)", ErrFrameTooLarge, length, MaxFrameSize)
	}
	kind := FrameKind(header[4])
	payload := make([]byte, length)
	if length > 0 {
		if _, err := io.ReadFull(r, payload); err != nil {
			return 0, nil, err
		}
	}
	if kind != KindData && kind != KindCtrl {
		return kind, nil, ErrUnknownFrameKind
	}
	return kind, payload, nil
}

type CtrlType string

const (
	CtrlHello        CtrlType = "hello"
	CtrlHelloOK      CtrlType = "hello_ok"
	CtrlRun          CtrlType = "run"
	CtrlAttach       CtrlType = "attach"
	CtrlStatus       CtrlType = "status"
	CtrlStatusResult CtrlType = "status_result"
	CtrlData         CtrlType = "data"
	CtrlAck          CtrlType = "ack"
	CtrlEnd          CtrlType = "end"
	CtrlShutdown     CtrlType = "shutdown"
	CtrlError        CtrlType = "error"
)

type Ctrl struct {
	Type    CtrlType      `json:"type"`
	Version int           `json:"version,omitempty"`
	Session string        `json:"session,omitempty"`
	Cwd     string        `json:"cwd,omitempty"`
	Args    []string      `json:"args,omitempty"`
	Prompt  string        `json:"prompt,omitempty"`
	Line    string        `json:"line,omitempty"`
	Message string        `json:"message,omitempty"`
	Status  *StatusReport `json:"status,omitempty"`
}

func WriteControl(w io.Writer, msg Ctrl) error {
	payload, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	return WriteFrame(w, KindCtrl, payload)
}

func ReadControl(r io.Reader) (Ctrl, error) {
	kind, payload, err := ReadFrame(r)
	if err != nil {
		return Ctrl{}, err
	}
	if kind != KindCtrl {
		return Ctrl{}, ErrUnknownFrameKind
	}
	var msg Ctrl
	if err := json.Unmarshal(payload, &msg); err != nil {
		return Ctrl{}, fmt.Errorf("daemon: decodificar mensagem de controle: %w", err)
	}
	return msg, nil
}

func NegotiateVersion(clientVersion int) (int, bool) {
	if clientVersion <= 0 {
		return 0, false
	}
	if clientVersion < ProtoVersion {
		return clientVersion, true
	}
	return ProtoVersion, true
}
