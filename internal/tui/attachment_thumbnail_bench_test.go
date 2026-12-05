package tui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/termimage"
)

func screenshotBlock(tb testing.TB, width, height int) qgruntime.ImageBlock {
	tb.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	state := uint32(2463534242)
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			c := color.NRGBA{R: 30, G: 30, B: 34, A: 255}
			if y > height/8 && (y/23)%3 == 0 && x > width/10 && x < width*9/10 {
				c = color.NRGBA{R: 200, G: 200, B: 205, A: 255}
				if (x*7+y*13)%11 < 4 {
					c = color.NRGBA{R: 90, G: 120, B: 200, A: 255}
				}
			}
			if x < width/12 {
				c = color.NRGBA{R: 45, G: 45, B: 52, A: 255}
			}
			state ^= state << 13
			state ^= state >> 17
			state ^= state << 5
			noise := uint8(state & 1)
			c.R += noise
			c.G += noise
			c.B += noise
			img.SetNRGBA(x, y, c)
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		tb.Fatal(err)
	}
	return qgruntime.ImageBlock{MediaType: "image/png", Data: encoded.Bytes()}
}

func BenchmarkAttachmentThumbnailTransmit(b *testing.B) {
	block := screenshotBlock(b, 3024, 1964)
	support := termimage.ImageSupport{Protocol: termimage.ImageProtocolKitty}
	var out bytes.Buffer
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		thumb, err := attachmentThumbnail(block)
		if err != nil {
			b.Fatal(err)
		}
		renderer := termimage.NewImageRenderer(support)
		renderer.Set(&termimage.ImageDraw{
			ID:           attachmentImageID,
			Animation:    thumb,
			State:        termimage.Idle,
			Columns:      attachmentPreviewCols,
			Rows:         attachmentPreviewRows,
			HeightPixels: attachmentPreviewHeightPixels,
		})
		out.Reset()
		if err := renderer.Render(&out); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(out.Len()), "transmit-bytes")
}
