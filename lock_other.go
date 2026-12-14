//go:build !darwin && !dragonfly && !freebsd && !linux && !netbsd && !openbsd

package location

import (
	"context"
	"errors"
	"os"
)

// Platforms without flock serialize database writes within this process.
var databaseLock = make(chan struct{}, 1)

func lockDatabase(ctx context.Context, _ string, wait bool) (func(), error) {
	if !wait {
		select {
		case databaseLock <- struct{}{}:
		default:
			return nil, errors.New("database lock is held")
		}
	} else {
		select {
		case databaseLock <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return func() { <-databaseLock }, nil
}

func openRegularNoFollow(name string) (*os.File, error) {
	before, err := os.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, errors.New("database sidecar is not a regular file")
	}
	file, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	after, err := file.Stat()
	if err == nil && after.Mode().IsRegular() && os.SameFile(before, after) {
		return file, nil
	}
	_ = file.Close()
	if err == nil {
		err = errors.New("database sidecar changed while opening")
	}
	return nil, err
}
