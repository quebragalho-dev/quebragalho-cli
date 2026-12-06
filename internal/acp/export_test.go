package acp

import "context"

func (a *Agent) Serve(ctx context.Context) error { return a.conn.Serve(ctx) }

func ImageBlock(base64Data, mimeType string) ContentBlock {
	return ContentBlock{Type: "image", Data: base64Data, MimeType: mimeType}
}
