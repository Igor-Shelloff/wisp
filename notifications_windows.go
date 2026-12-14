package main

import (
	"golang.org/x/sys/windows"
	"runtime"
)

func prepareNotificationThread() (func(), error) {
	runtime.LockOSThread()
	err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED)
	if err != nil && err != windows.Errno(1) {
		return runtime.UnlockOSThread, err
	}
	return func() { windows.CoUninitialize(); runtime.UnlockOSThread() }, nil
}
