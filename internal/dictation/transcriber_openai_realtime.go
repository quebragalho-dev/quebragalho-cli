package dictation

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/coder/websocket"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providers/providerio"
)

// OpenAI Realtime transcription-only wants 24kHz PCM16.
const openAIRealtimeSampleRate = 24000

type OpenAIRealtimeConfig struct {
	APIKey           string
	Model            string
	BaseURL          string
	writeErrInjector func() error
}

type openAIRealtimeTranscriber struct {
	cfg OpenAIRealtimeConfig
}

func NewOpenAIRealtimeTranscriber(cfg OpenAIRealtimeConfig) (Transcriber, error) {
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, &SetupError{
			Tool: "chave de API OpenAI",
			Hint: "defina OPENAI_API_KEY ou rode `qg auth` para usar o ditado com streaming",
		}
	}
	if cfg.Model == "" {
		cfg.Model = "gpt-4o-transcribe"
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = "wss://api.openai.com/v1/realtime?intent=transcription"
	}
	return &openAIRealtimeTranscriber{cfg: cfg}, nil
}

func (o *openAIRealtimeTranscriber) Transcribe(context.Context, []byte) (string, error) {
	return "", ErrStreamingUnsupported
}

func (o *openAIRealtimeTranscriber) SampleRate() int { return openAIRealtimeSampleRate }

func (o *openAIRealtimeTranscriber) StreamTranscribe(ctx context.Context, chunks <-chan []byte, onPartial func(string, bool)) (string, error) {
	conn, _, err := websocket.Dial(ctx, o.cfg.BaseURL, &websocket.DialOptions{
		HTTPHeader: http.Header{
			"Authorization": {"Bearer " + o.cfg.APIKey},
			"OpenAI-Beta":   {"realtime=v1"},
		},
	})
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("connecting to OpenAI Realtime: %s", providerio.Redact(err.Error(), o.cfg.APIKey))
	}
	defer conn.CloseNow()

	sessionUpdate := map[string]any{
		"type": "transcription_session.update",
		"session": map[string]any{
			"input_audio_format": "pcm16",
			"input_audio_transcription": map[string]any{
				"model": o.cfg.Model,
			},
		},
	}
	if err := o.writeJSON(ctx, conn, sessionUpdate); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("configuring OpenAI Realtime session: %s", providerio.Redact(err.Error(), o.cfg.APIKey))
	}

	writeErrCh := make(chan error, 1)
	go func() {
		for {
			select {
			case <-ctx.Done():
				writeErrCh <- ctx.Err()
				return
			case chunk, ok := <-chunks:
				if !ok {
					if err := o.writeJSON(ctx, conn, map[string]any{"type": "input_audio_buffer.commit"}); err != nil {
						writeErrCh <- err
						conn.CloseNow()
						return
					}
					writeErrCh <- nil
					return
				}
				appendMsg := map[string]any{
					"type":  "input_audio_buffer.append",
					"audio": base64.StdEncoding.EncodeToString(chunk),
				}
				if err := o.writeJSON(ctx, conn, appendMsg); err != nil {
					writeErrCh <- err
					conn.CloseNow()
					return
				}
			}
		}
	}()

	// OpenAI deltas are incremental (append), unlike Deepgram/sherpa's cumulative
	// text. Accumulate completed segments plus the in-progress delta buffer.
	var finalized, current strings.Builder
	compose := func() string {
		return strings.TrimSpace(finalized.String() + current.String())
	}
	committed := false
	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			if websocket.CloseStatus(err) == websocket.StatusNormalClosure {
				return compose(), nil
			}
			select {
			case werr := <-writeErrCh:
				if werr != nil {
					err = werr
				}
			default:
			}
			if ctx.Err() != nil {
				return compose(), ctx.Err()
			}
			return compose(), fmt.Errorf("OpenAI Realtime stream error: %s", providerio.Redact(err.Error(), o.cfg.APIKey))
		}
		if typ != websocket.MessageText {
			continue
		}
		evt := parseRealtimeEvent(data)
		switch evt.kind {
		case realtimeDelta:
			current.WriteString(evt.text)
			if onPartial != nil {
				onPartial(compose(), false)
			}
			if ctx.Err() != nil {
				return compose(), ctx.Err()
			}
		case realtimeCompleted:
			if evt.text != "" {
				if finalized.Len() > 0 {
					finalized.WriteString(" ")
				}
				finalized.WriteString(strings.TrimSpace(evt.text))
			}
			current.Reset()
			if onPartial != nil {
				onPartial(compose(), true)
			}
			if ctx.Err() != nil {
				return compose(), ctx.Err()
			}
			if committed {
				_ = conn.Close(websocket.StatusNormalClosure, "")
				return compose(), nil
			}
		case realtimeCommitted:
			committed = true
		case realtimeError:
			if ctx.Err() != nil {
				return compose(), ctx.Err()
			}
			return compose(), fmt.Errorf("OpenAI Realtime error: %s", providerio.Redact(evt.text, o.cfg.APIKey))
		}
		select {
		case werr := <-writeErrCh:
			if werr == nil {
				committed = true
			} else if ctx.Err() != nil {
				return compose(), ctx.Err()
			} else {
				return compose(), fmt.Errorf("OpenAI Realtime stream error: %s", providerio.Redact(werr.Error(), o.cfg.APIKey))
			}
		default:
		}
	}
}

type realtimeEventKind int

const (
	realtimeOther realtimeEventKind = iota
	realtimeDelta
	realtimeCompleted
	realtimeCommitted
	realtimeError
)

type realtimeEvent struct {
	kind realtimeEventKind
	text string
}

func parseRealtimeEvent(data []byte) realtimeEvent {
	var msg struct {
		Type       string `json:"type"`
		Delta      string `json:"delta"`
		Transcript string `json:"transcript"`
		Error      struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(data, &msg); err != nil {
		return realtimeEvent{kind: realtimeOther}
	}
	switch msg.Type {
	case "conversation.item.input_audio_transcription.delta":
		return realtimeEvent{kind: realtimeDelta, text: msg.Delta}
	case "conversation.item.input_audio_transcription.completed":
		return realtimeEvent{kind: realtimeCompleted, text: msg.Transcript}
	case "input_audio_buffer.committed":
		return realtimeEvent{kind: realtimeCommitted}
	case "error":
		return realtimeEvent{kind: realtimeError, text: msg.Error.Message}
	}
	return realtimeEvent{kind: realtimeOther}
}

func (o *openAIRealtimeTranscriber) writeJSON(ctx context.Context, conn *websocket.Conn, v any) error {
	if o.cfg.writeErrInjector != nil {
		if err := o.cfg.writeErrInjector(); err != nil {
			return err
		}
	}
	return writeJSON(ctx, conn, v)
}

func writeJSON(ctx context.Context, conn *websocket.Conn, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return conn.Write(ctx, websocket.MessageText, data)
}
