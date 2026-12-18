//go:build windows

package coveui

import (
	"syscall"
	"unsafe"
)

var shellExecuteW = syscall.NewLazyDLL("shell32.dll").NewProc("ShellExecuteW")

func openSystemTarget(target string) {
	p, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return
	}
	operation, _ := syscall.UTF16PtrFromString("open")
	go shellExecuteW.Call(0, uintptr(unsafe.Pointer(operation)), uintptr(unsafe.Pointer(p)), 0, 0, 1)
}
