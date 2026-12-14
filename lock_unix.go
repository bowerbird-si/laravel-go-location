//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package location

import (
	"context"
	"errors"
	"os"
	"syscall"
	"time"
)

func lockDatabase(ctx context.Context, name string, wait bool) (func(), error) {
	lock, err := openRegular(name, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { _ = lock.Close() }, nil
		}
		if !wait || (!errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR)) {
			lock.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			lock.Close()
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

func openRegularNoFollow(name string) (*os.File, error) {
	return openRegular(name, os.O_RDONLY, 0)
}

func openRegular(name string, flags int, perm os.FileMode) (*os.File, error) {
	// Nonblocking open lets the descriptor check reject a FIFO without waiting.
	file, err := os.OpenFile(name, flags|syscall.O_NOFOLLOW|syscall.O_CLOEXEC|syscall.O_NONBLOCK, perm)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err == nil && info.Mode().IsRegular() {
		return file, nil
	}
	_ = file.Close()
	if err == nil {
		err = errors.New("database sidecar is not a regular file")
	}
	return nil, err
}
