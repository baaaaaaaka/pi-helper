package provider

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

func exchangeModels(source, target string) error {
	from, err := windows.UTF16PtrFromString(source)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	backup, err := windows.UTF16PtrFromString(displacedFile(source))
	if err != nil {
		return err
	}
	replace := windows.NewLazySystemDLL("kernel32.dll").NewProc("ReplaceFileW")
	ok, _, err := replace.Call(uintptr(unsafe.Pointer(to)), uintptr(unsafe.Pointer(from)), uintptr(unsafe.Pointer(backup)), 0, 0, 0)
	if ok != 0 {
		return nil
	}
	return err
}

func displacedFile(source string) string { return source + ".previous" }
