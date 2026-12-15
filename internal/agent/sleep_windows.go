package agent

import (
	"context"
	"runtime"

	"golang.org/x/sys/windows"
)

func inhibitSleep(ctx context.Context) error {
	const continuous, systemRequired = 0x80000000, 0x00000001
	setState := windows.NewLazySystemDLL("kernel32.dll").NewProc("SetThreadExecutionState")
	// The execution state belongs to the calling OS thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if ok, _, err := setState.Call(continuous | systemRequired); ok == 0 {
		return err
	}
	<-ctx.Done()
	setState.Call(continuous)
	return nil
}
