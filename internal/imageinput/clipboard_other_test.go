//go:build !darwin

package imageinput

import (
	"errors"
	"testing"
)

func TestReadClipboardContentNativeStubIsUnavailable(t *testing.T) {
	_, err := readClipboardContentNative(false)
	if !errors.Is(err, errNativeClipboardUnavailable) {
		t.Fatalf("err = %v, want errNativeClipboardUnavailable", err)
	}
}
