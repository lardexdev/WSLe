//go:build windows

package main

import (
	"strings"
	"syscall"
	"unsafe"
)

func systemLocaleItalian() bool {
	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	proc := kernel32.NewProc("GetUserDefaultLocaleName")
	buf := make([]uint16, 85)
	r, _, _ := proc.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if r > 0 {
		return strings.HasPrefix(strings.ToLower(syscall.UTF16ToString(buf)), "it")
	}
	return false
}
