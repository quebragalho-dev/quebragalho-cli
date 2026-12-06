//go:build darwin

package imageinput

import (
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

const nsBitmapImageFileTypePNG = 4

var darwinImageTypes = []string{"public.png", "public.tiff", "public.jpeg", "com.compuserve.gif"}

var (
	appKitOnce sync.Once
	appKitErr  error

	objcAutoreleasePoolPush func() uintptr
	objcAutoreleasePoolPop  func(pool uintptr)
)

func loadAppKit() error {
	appKitOnce.Do(func() {
		if _, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_LAZY|purego.RTLD_GLOBAL); err != nil {
			appKitErr = fmt.Errorf("abrindo AppKit: %w", err)
			return
		}
		lib, err := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			appKitErr = fmt.Errorf("abrindo libobjc: %w", err)
			return
		}
		purego.RegisterLibFunc(&objcAutoreleasePoolPush, lib, "objc_autoreleasePoolPush")
		purego.RegisterLibFunc(&objcAutoreleasePoolPop, lib, "objc_autoreleasePoolPop")
		for _, name := range []string{"NSPasteboard", "NSURL", "NSArray", "NSDictionary", "NSString", "NSData", "NSBitmapImageRep"} {
			if objc.GetClass(name) == 0 {
				appKitErr = fmt.Errorf("classe %s ausente", name)
				return
			}
		}
	})
	return appKitErr
}

func withAutoreleasePool(fn func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := objcAutoreleasePoolPush()
	defer objcAutoreleasePoolPop(pool)
	fn()
}

func readClipboardContentNative(imageWithFiles bool) (ClipboardContent, error) {
	if err := loadAppKit(); err != nil {
		return ClipboardContent{}, errNativeClipboardUnavailable
	}
	return runClipboardRead(func() (ClipboardContent, error) {
		return readPasteboardContent(imageWithFiles, func() objc.ID {
			return objc.ID(objc.GetClass("NSPasteboard")).Send(objc.RegisterName("generalPasteboard"))
		})
	})
}

func readPasteboardContent(imageWithFiles bool, pasteboard func() objc.ID) (content ClipboardContent, err error) {
	if err := loadAppKit(); err != nil {
		return ClipboardContent{}, errNativeClipboardUnavailable
	}
	withAutoreleasePool(func() {
		content, err = readPasteboardContentInPool(imageWithFiles, pasteboard())
	})
	return content, err
}

func readPasteboardContentInPool(imageWithFiles bool, pb objc.ID) (ClipboardContent, error) {
	if pb == 0 {
		return ClipboardContent{}, errNativeClipboardUnavailable
	}
	var files []string
	items := pb.Send(objc.RegisterName("readObjectsForClasses:options:"),
		objc.ID(objc.GetClass("NSArray")).Send(objc.RegisterName("arrayWithObject:"), objc.ID(objc.GetClass("NSURL"))),
		objc.ID(objc.GetClass("NSDictionary")).Send(objc.RegisterName("dictionary")))
	if items != 0 {
		n := objc.Send[uint](items, objc.RegisterName("count"))
		for i := uint(0); i < n; i++ {
			u := items.Send(objc.RegisterName("objectAtIndex:"), i)
			if u == 0 || !objc.Send[bool](u, objc.RegisterName("isFileURL")) {
				continue
			}
			path := nsStringGo(u.Send(objc.RegisterName("path")))
			if path == "" {
				continue
			}
			files = append(files, path)
		}
	}
	if len(files) > 0 && !imageWithFiles {
		return ClipboardContent{Files: files}, nil
	}

	offered := ""
	if types := pb.Send(objc.RegisterName("types")); types != 0 {
		for _, t := range darwinImageTypes {
			if objc.Send[bool](types, objc.RegisterName("containsObject:"), nsStringFrom(t)) {
				offered = t
				break
			}
		}
	}
	if offered == "" {
		return ClipboardContent{Files: files}, nil
	}

	png := pb.Send(objc.RegisterName("dataForType:"), nsStringFrom(offered))
	if png != 0 && offered != "public.png" {
		png = pngFromBitmapData(png)
	}
	if png == 0 {
		return ClipboardContent{}, ErrClipboardImageUnreadable
	}
	img, err := imageContentFromBytes(nsDataCopy(png))
	if err != nil {
		return ClipboardContent{}, err
	}
	img.Files = files
	return img, nil
}

func pngFromBitmapData(data objc.ID) objc.ID {
	rep := objc.ID(objc.GetClass("NSBitmapImageRep")).Send(objc.RegisterName("imageRepWithData:"), data)
	if rep == 0 {
		return 0
	}
	return rep.Send(objc.RegisterName("representationUsingType:properties:"),
		uint(nsBitmapImageFileTypePNG),
		objc.ID(objc.GetClass("NSDictionary")).Send(objc.RegisterName("dictionary")))
}

func nsDataCopy(data objc.ID) []byte {
	n := objc.Send[uint](data, objc.RegisterName("length"))
	if n == 0 {
		return nil
	}
	buf := make([]byte, n)
	data.Send(objc.RegisterName("getBytes:length:"), unsafe.Pointer(&buf[0]), n)
	return buf
}

func nsStringFrom(s string) objc.ID {
	cstr := append([]byte(s), 0)
	return objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), unsafe.Pointer(&cstr[0]))
}

func nsStringGo(s objc.ID) string {
	if s == 0 {
		return ""
	}
	cstr := objc.Send[*byte](s, objc.RegisterName("UTF8String"))
	if cstr == nil {
		return ""
	}
	n := 0
	for *(*byte)(unsafe.Add(unsafe.Pointer(cstr), n)) != 0 {
		n++
	}
	return string(unsafe.Slice(cstr, n))
}
