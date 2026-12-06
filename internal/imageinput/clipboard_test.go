package imageinput

import (
	"reflect"
	"testing"
)

func TestImageMIMETypesFiltersAndPreservesRaw(t *testing.T) {
	list := []byte("text/plain\nimage/png\n  image/jpeg  \nTARGETS\n" +
		"image/png; rm -rf ~\n")
	got := imageMIMETypes(list)
	want := []string{"image/png", "image/jpeg", "image/png; rm -rf ~"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("imageMIMETypes = %#v, want %#v", got, want)
	}
}

func TestImageMIMETypesEmpty(t *testing.T) {
	if got := imageMIMETypes([]byte("text/plain\nTARGETS\n")); got != nil {
		t.Fatalf("expected no image types, got %#v", got)
	}
}

func TestReadClipboardImage(t *testing.T) {
	data, mediaType, err := ReadClipboardImage()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if data == nil {
		if mediaType != "" {
			t.Fatalf("expected empty media type when no image, got %q", mediaType)
		}
		return
	}
	validTypes := map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}
	if !validTypes[mediaType] {
		t.Errorf("mediaType = %q, want one of png/jpeg/gif/webp", mediaType)
	}
}
