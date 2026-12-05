//go:build windows

package dictation

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procGetUserDefaultLocaleName = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetUserDefaultLocaleName")

var userLocaleName func() (string, error) = kernelUserLocaleName

func kernelUserLocaleName() (string, error) {
	buf := make([]uint16, 85) // LOCALE_NAME_MAX_LENGTH
	r1, _, e1 := procGetUserDefaultLocaleName.Call(
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
	)
	if r1 == 0 {
		if e1 != nil {
			return "", e1
		}
		return "", errors.New("GetUserDefaultLocaleName failed")
	}
	return windows.UTF16ToString(buf), nil
}

func SystemLanguage() string {
	name, err := userLocaleName()
	if err != nil {
		return ""
	}
	return LanguageFromLocale(name)
}
