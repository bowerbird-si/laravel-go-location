package location

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/bowerbird-si/laravel-go-mmdb"
)

// StorageDisk is the streaming subset of PHP's Filesystem used by LocalMaxMindDatabase.
// LastModified is retained for compatibility. Refresh hashes the bytes read at each TTL. Write should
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
	source, err := db.disk.Read(ctx, db.storagePath)
	if err != nil || source == nil {
		return maxMindError(ErrDatabaseInvalid, "read shared database", "")
	}
	defer source.Close()
	return db.store(ctx, source, func(digest string) error { return db.writeVersion(digest) })
}

// Install validates and atomically replaces the local database, as in PHP's
// LocalMaxMindDatabase::install. When configured, it also publishes to shared storage.
// Verification runs synchronously under the database file lock. On platforms
// without flock the lock is process-local.
func (db *LocalMaxMindDatabase) Install(ctx context.Context, sourcePath string) error {
	return db.locked(ctx, true, func() error {
		source, err := os.Open(sourcePath)
		if err != nil {
			return maxMindError(ErrDatabaseInvalid, "open source database", "")
		}
		defer source.Close()
		return db.store(ctx, source, func(digest string) error {
			if db.disk != nil {
				if err := db.publish(ctx); err != nil {
					return err
				}
			}
			if err := db.writeVersion(digest); err != nil {
				return err
			}
			return db.markChecked()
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
	return nil
}

func (db *LocalMaxMindDatabase) store(ctx context.Context, source io.Reader, committed func(string) error) error {
	temp, err := os.CreateTemp(db.Directory(), ".maxmind-install-*")
	if err != nil {
		return maxMindError(ErrDatabaseInvalid, "create temporary database", "")
	}
	defer os.Remove(temp.Name())
	hash := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(temp, hash), io.LimitReader(contextReader{ctx, source}, limitPlusOne(db.maxBytes)))
	closeErr := temp.Close()
	if err := ctx.Err(); err != nil {
		return err
	}
	if copyErr != nil || closeErr != nil || n > db.maxBytes {
		return maxMindError(ErrDatabaseInvalid, "copy database", "")
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	localReaders.Lock()
	old := localReaders.get(db.path)
	localReaders.Unlock()
	if old.digest == digest {
		if info, err := os.Stat(db.path); err == nil && old.matches(db.path, info) {
			if meta, err := old.reader.Metadata(); err == nil && compatibleMMDBType(meta.DatabaseType, db.localType) {
				return committed(digest)
			}
		}
	}
	reader, err := mmdb.Open(temp.Name(), mmdb.WithMaxFileSize(db.maxBytes))
	if err != nil {
		return maxMindError(ErrDatabaseInvalid, "open candidate database", "")
	}
	verifyErr := reader.Verify()
	meta, metaErr := reader.Metadata()
	if verifyErr != nil || metaErr != nil {
		return maxMindError(ErrDatabaseInvalid, "verify candidate database", "")
	}
	dbType := meta.DatabaseType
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
	info, err := os.Stat(temp.Name())
	if err != nil {
		return maxMindError(ErrDatabaseInvalid, "stat candidate database", "")
	}
	localReaders.Lock()
	err = os.Rename(temp.Name(), db.path)
	if err == nil {
		localReaders.put(localReader{db.path, info, reader, digest})
	}
	localReaders.Unlock()
	if err != nil {
		return maxMindError(ErrDatabaseInvalid, "replace database", "")
	}
	return committed(digest)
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

func (db *LocalMaxMindDatabase) writeVersion(digest string) error {
	if err := db.writeMetadata(".version", digest); err != nil {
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

// MaxMindDriver has value receivers and can be created as a literal. Keep one
// process-wide slot so copies reuse a reader without retaining every path seen.
type localReader struct {
	path   string
	info   os.FileInfo
	reader *mmdb.Reader
	digest string
}

func (old localReader) matches(path string, info os.FileInfo) bool {
	return old.path == path && old.info != nil && os.SameFile(old.info, info) && old.info.Size() == info.Size() && old.info.ModTime() == info.ModTime()
}

var localReaders struct {
	sync.Mutex
	readerCache
}

// Most recently used first. Callers hold the lock only while accessing the
// cache or opening a file. In-flight lookups keep their own reader reference.
type readerCache [8]localReader

func (c *readerCache) get(path string) localReader {
	for i, entry := range c {
		if entry.path == path {
			copy(c[1:], c[:i])
			c[0] = entry
			return entry
		}
	}
	return localReader{}
}

func (c *readerCache) put(entry localReader) {
	if c.get(entry.path).reader == nil {
		copy(c[1:], c[:len(c)-1])
	}
	c[0] = entry
}

func loadLocalReader(path string, limit int64) (*mmdb.Reader, error) {
	localReaders.Lock()
	defer localReaders.Unlock()
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, maxMindError(ErrNotFound, "open database", "")
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, maxMindError(ErrDatabaseInvalid, "open database", "")
	}
	old := localReaders.get(path)
	if old.matches(path, info) {
		return old.reader, nil
	}
	r, err := mmdb.Open(path, mmdb.WithMaxFileSize(limit))
	if err != nil {
		return nil, maxMindError(ErrDatabaseInvalid, "open database", "")
	}
	localReaders.put(localReader{path: path, info: info, reader: r})
	return r, nil
}
