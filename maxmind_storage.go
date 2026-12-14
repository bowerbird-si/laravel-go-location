package location

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/oschwald/maxminddb-golang/v2"
)

// StorageDisk is the streaming subset of PHP's Filesystem used by LocalMaxMindDatabase.
// LastModified must change when a different database is published. Write should
// replace the remote object atomically, publishing only a complete stream.
type StorageDisk interface {
	LastModified(ctx context.Context, path string) (time.Time, error)
	Read(ctx context.Context, path string) (io.ReadCloser, error)
	Write(ctx context.Context, path string, contents io.Reader) error
}

// LocalMaxMindDatabase is PHP's LocalMaxMindDatabase cache and atomic installer.
type LocalMaxMindDatabase struct {
	path        string
	localType   string
	disk        StorageDisk
	storagePath string
	ttl         time.Duration
	maxBytes    int64
}

// NewLocalMaxMindDatabase maps PHP's local MaxMind database and storage settings to a cache.
func NewLocalMaxMindDatabase(cfg MaxMindConfig) *LocalMaxMindDatabase {
	if cfg.StoragePath == "" {
		cfg.StoragePath = "maxmind/GeoLite2-City.mmdb"
	}
	if cfg.StorageTTL == 0 {
		cfg.StorageTTL = time.Hour
	}
	return &LocalMaxMindDatabase{
		path: cfg.LocalPath, localType: cfg.LocalType, disk: cfg.StorageDisk,
		storagePath: cfg.StoragePath, ttl: cfg.StorageTTL, maxBytes: databaseLimit(cfg.MaxDatabaseBytes),
	}
}

// Directory returns the configured cache directory, as in PHP's LocalMaxMindDatabase::directory.
func (db *LocalMaxMindDatabase) Directory() string { return filepath.Dir(db.path) }

// Path checks the shared cache if due and returns the local path, as in PHP's
// LocalMaxMindDatabase::path. An unavailable shared disk leaves the last local database in use.
func (db *LocalMaxMindDatabase) Path(ctx context.Context) string {
	if db.path != "" && db.disk != nil && ctx.Err() == nil && db.expired() {
		_, statErr := os.Stat(db.path)
		_ = db.locked(ctx, statErr != nil, func() error {
			if !db.expired() {
				return nil
			}
			defer func() {
				if _, err := os.Stat(db.path); err == nil && ctx.Err() == nil {
					_ = db.markChecked()
				}
			}()
			return db.refresh(ctx)
		})
	}
	return db.path
}

func (db *LocalMaxMindDatabase) expired() bool {
	if info, err := os.Stat(db.path); err != nil || !info.Mode().IsRegular() {
		return true
	}
	info, err := os.Lstat(db.path + ".checked")
	return err != nil || !info.Mode().IsRegular() || time.Since(info.ModTime()) >= db.ttl
}

func (db *LocalMaxMindDatabase) refresh(ctx context.Context) error {
	modified, err := db.disk.LastModified(ctx, db.storagePath)
	if err != nil {
		return maxMindError(ErrDatabaseInvalid, "check shared database version", "")
	}
	if _, err := os.Stat(db.path); err == nil {
		if db.matchesVersion(modified) {
			return nil
		}
	}
	source, err := db.disk.Read(ctx, db.storagePath)
	if err != nil || source == nil {
		return maxMindError(ErrDatabaseInvalid, "read shared database", "")
	}
	defer source.Close()
	return db.store(ctx, source, func() error { return db.writeVersion(modified) })
}

// Install validates and atomically replaces the local database, as in PHP's
// LocalMaxMindDatabase::install. When configured, it also publishes to shared storage.
func (db *LocalMaxMindDatabase) Install(ctx context.Context, sourcePath string) error {
	return db.locked(ctx, true, func() error {
		source, err := os.Open(sourcePath)
		if err != nil {
			return maxMindError(ErrDatabaseInvalid, "open source database", "")
		}
		defer source.Close()
		return db.store(ctx, source, func() error {
			if db.disk == nil {
				info, err := os.Stat(db.path)
				if err != nil {
					return maxMindError(ErrDatabaseInvalid, "stat installed database", "")
				}
				if err := db.writeVersion(info.ModTime()); err != nil {
					return err
				}
				return db.markChecked()
			}
			return db.publish(ctx)
		})
	})
}

func (db *LocalMaxMindDatabase) publish(ctx context.Context) error {
	current, err := os.Open(db.path)
	if err != nil {
		return maxMindError(ErrDatabaseInvalid, "open installed database", "")
	}
	defer current.Close()
	if err := db.disk.Write(ctx, db.storagePath, contextReader{ctx, current}); err != nil {
		// Keep the installed file and suppress refresh until the next TTL window.
		_ = db.markChecked()
		return maxMindError(ErrDatabaseInvalid, "publish database", "")
	}
	modified, err := db.disk.LastModified(ctx, db.storagePath)
	if err != nil {
		return maxMindError(ErrDatabaseInvalid, "check published database version", "")
	}
	if err := db.writeVersion(modified); err != nil {
		return err
	}
	return db.markChecked()
}

func (db *LocalMaxMindDatabase) store(ctx context.Context, source io.Reader, committed func() error) error {
	temp, err := os.CreateTemp(db.Directory(), ".maxmind-install-*")
	if err != nil {
		return maxMindError(ErrDatabaseInvalid, "create temporary database", "")
	}
	defer os.Remove(temp.Name())
	n, copyErr := io.Copy(temp, io.LimitReader(contextReader{ctx, source}, limitPlusOne(db.maxBytes)))
	closeErr := temp.Close()
	if err := ctx.Err(); err != nil {
		return err
	}
	if copyErr != nil || closeErr != nil || n > db.maxBytes {
		return maxMindError(ErrDatabaseInvalid, "copy database", "")
	}
	reader, err := maxminddb.Open(temp.Name())
	if err != nil {
		return maxMindError(ErrDatabaseInvalid, "open candidate database", "")
	}
	verifyErr := reader.Verify()
	dbType := reader.Metadata.DatabaseType
	closeErr = reader.Close()
	if verifyErr != nil || closeErr != nil {
		return maxMindError(ErrDatabaseInvalid, "verify candidate database", "")
	}
	if !compatibleMMDBType(dbType, db.localType) {
		return maxMindError(ErrDatabaseInvalid, "verify candidate database type", "")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if db.disk != nil {
		// An interrupted install must not leave the old version attached to a new file.
		if err := os.Remove(db.path + ".version"); err != nil && !errors.Is(err, os.ErrNotExist) {
			return maxMindError(ErrDatabaseInvalid, "invalidate database version", "")
		}
	}
	if err := os.Rename(temp.Name(), db.path); err != nil {
		return maxMindError(ErrDatabaseInvalid, "replace database", "")
	}
	return committed()
}

func (db *LocalMaxMindDatabase) locked(ctx context.Context, wait bool, fn func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if db.path == "" {
		return maxMindError(ErrInvalidConfig, "configure database", "local path is required")
	}
	if err := os.MkdirAll(db.Directory(), 0700); err != nil {
		return maxMindError(ErrDatabaseInvalid, "create database directory", "")
	}
	unlock, err := lockDatabase(ctx, db.path+".lock", wait)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return maxMindError(ErrDatabaseInvalid, "lock database", "")
	}
	defer unlock()
	return fn()
}

func (db *LocalMaxMindDatabase) matchesVersion(modified time.Time) bool {
	f, err := openRegularNoFollow(db.path + ".version")
	if err != nil {
		return false
	}
	defer f.Close()
	version, err := io.ReadAll(io.LimitReader(f, 64))
	return err == nil && string(version) == versionString(modified)
}

func versionString(modified time.Time) string {
	return strconv.FormatInt(modified.UnixNano(), 10)
}

func (db *LocalMaxMindDatabase) writeVersion(modified time.Time) error {
	if err := db.writeMetadata(".version", versionString(modified)); err != nil {
		return maxMindError(ErrDatabaseInvalid, "write database version", "")
	}
	return nil
}

func (db *LocalMaxMindDatabase) markChecked() error {
	if err := db.writeMetadata(".checked", ""); err != nil {
		return maxMindError(ErrDatabaseInvalid, "mark database checked", "")
	}
	return nil
}

func (db *LocalMaxMindDatabase) writeMetadata(suffix, value string) error {
	f, err := os.CreateTemp(db.Directory(), ".maxmind-meta-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.WriteString(value)
	closeErr := f.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return err
	}
	return os.Rename(f.Name(), db.path+suffix)
}
