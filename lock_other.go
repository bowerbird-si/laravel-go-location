//go:build !darwin && !dragonfly && !freebsd && !linux && !netbsd && !openbsd

package location

import (
	"context"
	"errors"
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
