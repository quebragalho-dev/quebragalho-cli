//go:build !darwin

package imageinput

func readClipboardContentNative(bool) (ClipboardContent, error) {
	return ClipboardContent{}, errNativeClipboardUnavailable
}
