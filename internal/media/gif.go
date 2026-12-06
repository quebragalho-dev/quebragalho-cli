package media

import (
	"bytes"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/image/draw"
)

const maxGIFBytes = 64 << 20

func IsAnimatedGIF(data io.Reader) (bool, error) {
	limited := io.LimitReader(data, maxGIFBytes+1)
	decoded, err := gif.DecodeAll(limited)
	if err != nil {
		return false, fmt.Errorf("não foi possível ler o GIF: %w", err)
	}
	return len(decoded.Image) > 1, nil
}

func IsAnimatedGIFFile(path, workspaceRoot string) bool {
	resolved := strings.TrimSpace(path)
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(workspaceRoot, resolved)
	}
	file, err := os.Open(resolved)
	if err != nil {
		return false
	}
	defer func() { _ = file.Close() }()
	animated, err := IsAnimatedGIF(io.LimitReader(file, maxGIFBytes+1))
	return err == nil && animated
}

func ExtractGIFFrames(data []byte, maxFrames, maxSide int) ([]Frame, float64, error) {
	if len(data) > maxGIFBytes {
		return nil, 0, fmt.Errorf("GIF grande demais (%s, limite %s) para extrair quadros", formatBytes(int64(len(data))), formatBytes(maxGIFBytes))
	}
	if maxFrames <= 0 {
		maxFrames = DefaultMaxFrames
	}
	if maxSide <= 0 {
		maxSide = DefaultMaxSide
	}
	decoded, err := gif.DecodeAll(bytes.NewReader(data))
	if err != nil {
		return nil, 0, fmt.Errorf("não foi possível ler o GIF: %w", err)
	}
	total := len(decoded.Image)
	if total == 0 {
		return nil, 0, fmt.Errorf("GIF sem quadros")
	}
	duration := gifDurationSec(decoded)
	pick := spacedIndexes(total, maxFrames)
	frames := make([]Frame, 0, len(pick))
	for position, index := range pick {
		scaled := scaleImageToSide(decoded.Image[index], maxSide)
		var encoded bytes.Buffer
		if err := jpeg.Encode(&encoded, scaled, &jpeg.Options{Quality: 85}); err != nil {
			return nil, 0, fmt.Errorf("codificar quadro %d do GIF: %w", index+1, err)
		}
		timestamp := 0.0
		if duration > 0 && len(pick) > 0 {
			timestamp = duration * float64(position) / float64(len(pick))
		}
		frames = append(frames, Frame{Data: bytes.Clone(encoded.Bytes()), TimestampSec: timestamp})
	}
	return frames, duration, nil
}

func gifDurationSec(decoded *gif.GIF) float64 {
	total := 0.0
	for _, delay := range decoded.Delay {
		total += float64(delay) / 100.0
	}
	return total
}

func spacedIndexes(total, max int) []int {
	if total <= 0 || max <= 0 {
		return nil
	}
	if total <= max {
		indexes := make([]int, total)
		for i := range indexes {
			indexes[i] = i
		}
		return indexes
	}
	indexes := make([]int, 0, max)
	for i := 0; i < max; i++ {
		indexes = append(indexes, i*(total-1)/(max-1))
	}
	return indexes
}

func scaleImageToSide(src image.Image, maxSide int) image.Image {
	bounds := src.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	largest := max(width, height)
	if largest <= maxSide || largest <= 0 {
		return src
	}
	scale := float64(maxSide) / float64(largest)
	dst := image.NewRGBA(image.Rect(0, 0, int(float64(width)*scale+0.5), int(float64(height)*scale+0.5)))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, bounds, draw.Over, nil)
	return dst
}
