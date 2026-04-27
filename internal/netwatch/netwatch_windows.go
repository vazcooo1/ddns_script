//go:build windows

package netwatch

import (
	"context"
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	iphlpapi                    = windows.NewLazySystemDLL("iphlpapi.dll")
	procNotifyIpInterfaceChange = iphlpapi.NewProc("NotifyIpInterfaceChange")
	procCancelMibChangeNotify2  = iphlpapi.NewProc("CancelMibChangeNotify2")
)

// Watch subscribes to Windows IP interface change notifications. Whenever the
// OS reports a change (adapter up/down, IP address change, default route
// flip), a signal is sent on the returned channel (coalesced — buffer of 1).
// The channel is closed when ctx is cancelled. A debouncer should sit between
// this channel and any real work, since Windows may fire several events in
// quick succession during one logical "the internet reconnected" moment.
func Watch(ctx context.Context) (<-chan struct{}, error) {
	events := make(chan struct{}, 1)
	var handle uintptr

	cb := syscall.NewCallback(func(_, _, _ uintptr) uintptr {
		select {
		case events <- struct{}{}:
		default:
			// previous event still pending — coalesce
		}
		return 0
	})

	const afUnspec = 0
	const initialNotificationFalse = 0

	r1, _, err := procNotifyIpInterfaceChange.Call(
		uintptr(afUnspec),
		cb,
		0,
		uintptr(initialNotificationFalse),
		uintptr(unsafe.Pointer(&handle)),
	)
	if r1 != 0 {
		return nil, fmt.Errorf("NotifyIpInterfaceChange: win32 status %d: %v", r1, err)
	}

	go func() {
		<-ctx.Done()
		if handle != 0 {
			// CancelMibChangeNotify2 blocks until all in-flight callbacks return,
			// so it's safe to close(events) immediately after it unblocks.
			procCancelMibChangeNotify2.Call(handle)
		}
		close(events)
	}()

	return events, nil
}
