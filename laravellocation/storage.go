package laravellocation

import (
	"context"
	"io"

	"github.com/bowerbird-si/laravel-go-location"
	"go.laravel.com/storage"
)

// storageDiskAdapter uses a lazy disk so Laravel resolves the application's
// registered disk from the context of each operation.
type storageDiskAdapter struct {
	*storage.Disk
}

var _ location.StorageDisk = storageDiskAdapter{}

func newStorageDiskAdapter(name string) storageDiskAdapter {
	return storageDiskAdapter{Disk: storage.Use(name)}
}

func (d storageDiskAdapter) Read(ctx context.Context, path string) (io.ReadCloser, error) {
	file, err := d.ReadStream(ctx, path)
	if err != nil {
		return nil, err
	}
	return file, nil
}

func (d storageDiskAdapter) Write(ctx context.Context, path string, contents io.Reader) error {
	return d.WriteStream(ctx, path, contents)
}
