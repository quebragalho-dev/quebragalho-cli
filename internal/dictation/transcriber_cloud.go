package dictation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/providers/providerio"
)

type CloudConfig struct {
	Provider string
	BaseURL  string // e.g. https://api.groq.com/openai/v1
	APIKey   string
	Model    string
	Language string

	HTTPClient *http.Client
}

type cloudTranscriber struct {
	cfg CloudConfig
}

func NewCloudTranscriber(cfg CloudConfig) (Transcriber, error) {
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, &SetupError{
			Tool: "chave de API " + cfg.Provider,
			Hint: fmt.Sprintf("rode `qg auth` para definir uma chave %s e usar o ditado na nuvem", cfg.Provider),
		}
	}
	if cfg.Model == "" {
		return nil, fmt.Errorf("dictation: no model configured for provider %q", cfg.Provider)
	}
	base, err := providerio.NormalizeBaseURL(cfg.BaseURL, cfg.BaseURL, cfg.Provider)
	if err != nil {
		return nil, err
	}
	cfg.BaseURL = base
	return &cloudTranscriber{cfg: cfg}, nil
}

func (c *cloudTranscriber) Transcribe(ctx context.Context, audio []byte) (string, error) {
	if len(audio) == 0 {
		return "", errors.New("no audio to transcribe")
	}
	body, contentType, err := c.buildMultipart(audio)
	if err != nil {
		return "", err
	}
	endpoint := c.cfg.BaseURL + "/audio/transcriptions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)

	resp, err := providerio.HTTPClient(c.cfg.HTTPClient).Do(req)
	if err != nil {
		return "", fmt.Errorf("%s transcription request failed: %w", c.cfg.Provider, err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		msg := providerio.ClassifiedError(resp.StatusCode, strings.TrimSpace(string(respBody)), c.cfg.APIKey)
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return "", &AuthError{Provider: c.cfg.Provider, Message: msg}
		}
		return "", errors.New(msg)
	}
	var parsed struct {
		Text  string `json:"text"`
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return "", fmt.Errorf("%s transcription: could not parse response: %w", c.cfg.Provider, err)
	}
	if parsed.Error.Message != "" {
		return "", fmt.Errorf("%s transcription error: %s", c.cfg.Provider, providerio.Redact(parsed.Error.Message, c.cfg.APIKey))
	}
	return strings.TrimSpace(parsed.Text), nil
}

// Groq shares OpenAI's /audio/transcriptions multipart shape (file/model/response_format fields).
func (c *cloudTranscriber) buildMultipart(audio []byte) ([]byte, string, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	fw, err := w.CreateFormFile("file", SniffFormat(audio).FileName())
	if err != nil {
		return nil, "", err
	}
	if _, err := fw.Write(audio); err != nil {
		return nil, "", err
	}
	if err := w.WriteField("model", c.cfg.Model); err != nil {
		return nil, "", err
	}
	if err := w.WriteField("response_format", "json"); err != nil {
		return nil, "", err
	}
	if c.cfg.Language != "" {
		if err := w.WriteField("language", c.cfg.Language); err != nil {
			return nil, "", err
		}
	}
	if err := w.Close(); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), w.FormDataContentType(), nil
}

// Groq has no streaming product; OpenAI batch is one-shot.
func (c *cloudTranscriber) StreamTranscribe(context.Context, <-chan []byte, func(string, bool)) (string, error) {
	return "", ErrStreamingUnsupported
}

var ErrStreamingUnsupported = errors.New("this transcription provider does not support streaming")
