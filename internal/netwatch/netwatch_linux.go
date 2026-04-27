//go:build linux

package netwatch

import (
	"context"
	"fmt"

	"golang.org/x/sys/unix"
)

// Watch subscribes to AF_NETLINK / NETLINK_ROUTE for link, address, and route
// changes. Each notification fires a non-blocking send on the returned
// channel (buffer of 1 — duplicate events coalesce). The channel closes when
// ctx is cancelled. Service-side debouncing handles event bursts.
//
// Safety design: the cancel goroutine closes the fd first, which causes any
// in-progress Recvfrom to return EBADF and the reader goroutine to exit. The
// cancel goroutine then waits for the reader to confirm exit via a readerDone
// channel before closing the events channel, eliminating the race between a
// non-blocking send in the reader and close(events) in the canceller.
func Watch(ctx context.Context) (<-chan struct{}, error) {
	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_RAW|unix.SOCK_CLOEXEC, unix.NETLINK_ROUTE)
	if err != nil {
		return nil, fmt.Errorf("netlink socket: %w", err)
	}

	const groups = unix.RTMGRP_LINK |
		unix.RTMGRP_IPV4_IFADDR | unix.RTMGRP_IPV6_IFADDR |
		unix.RTMGRP_IPV4_ROUTE | unix.RTMGRP_IPV6_ROUTE

	if err := unix.Bind(fd, &unix.SockaddrNetlink{Family: unix.AF_NETLINK, Groups: groups}); err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("netlink bind: %w", err)
	}

	events := make(chan struct{}, 1)
	readerDone := make(chan struct{})

	go func() {
		defer close(readerDone)
		buf := make([]byte, 8192)
		for {
			n, _, err := unix.Recvfrom(fd, buf, 0)
			if err != nil || n <= 0 {
				// Any read error or empty result terminates the watcher. The
				// expected case is EBADF after the cancel goroutine closes the
				// fd; transient netlink errors are also treated as permanent
				// shutdown. Service falls back to poll-only mode (logged in
				// service.Run when Watch returns an unavailable channel).
				return
			}
			select {
			case events <- struct{}{}:
			default:
				// Previous event still pending — coalesce.
			}
		}
	}()

	go func() {
		<-ctx.Done()
		// Close the fd first: this unblocks Recvfrom in the reader goroutine.
		_ = unix.Close(fd)
		// Wait for the reader to exit before closing the channel, so there is
		// no window where the reader could send on a closed channel.
		<-readerDone
		close(events)
	}()

	return events, nil
}
