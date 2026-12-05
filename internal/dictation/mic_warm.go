package dictation

import (
	"sync"
	"time"
)

const warmMicTTL = 3 * time.Second

var warmMic struct {
	mu     sync.Mutex
	stream micStream
	rate   int
	gen    int
}

func WarmMicrophone(opts RecorderOptions) {
	open := opts.openMic
	if open == nil {
		open = openNativeMic
	}
	opts = opts.withDefaults()
	if !opts.useNativeMic() {
		return
	}
	warmMic.mu.Lock()
	defer warmMic.mu.Unlock()
	if warmMic.stream != nil {
		return
	}
	stream, err := open(opts.SampleRate)
	if err != nil {
		return
	}
	warmMic.stream, warmMic.rate = stream, opts.SampleRate
	warmMic.gen++
	gen := warmMic.gen
	time.AfterFunc(warmMicTTL, func() {
		warmMic.mu.Lock()
		defer warmMic.mu.Unlock()
		if warmMic.stream != nil && warmMic.gen == gen {
			_ = warmMic.stream.Close()
			warmMic.stream = nil
		}
	})
}

func openMicPreferWarm(sampleRate int) (micStream, error) {
	warmMic.mu.Lock()
	stream, rate := warmMic.stream, warmMic.rate
	warmMic.stream = nil
	warmMic.mu.Unlock()
	if stream != nil {
		if rate == sampleRate {
			return stream, nil
		}
		_ = stream.Close()
	}
	return openNativeMic(sampleRate)
}
