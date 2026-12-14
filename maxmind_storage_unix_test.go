//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package location_test

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/bowerbird-si/laravel-go-location"
)

func TestMaxMindSidecarSymlinks(t *testing.T) {
	c := maxMindFixture(t)
	source := writeSyntheticMMDB(t, c)
	dir := t.TempDir()
	filename := filepath.Join(dir, "local.mmdb")
	target := filepath.Join(dir, "unrelated")
	version := time.Now()
	contents := strconv.FormatInt(version.UnixNano(), 10)
	if err := os.WriteFile(target, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	symlink := func(suffix string) {
		t.Helper()
		if err := os.Remove(filename + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filename+suffix); err != nil {
			t.Fatal(err)
		}
	}
	assertUnchanged := func() {
		t.Helper()
		if got, err := os.ReadFile(target); err != nil || string(got) != contents {
			t.Fatalf("symlink target was changed: %q, %v", got, err)
		}
	}
	db := location.NewLocalMaxMindDatabase(location.MaxMindConfig{LocalPath: filename})
	symlink(".checked")
	symlink(".version")
	if err := db.Install(t.Context(), source); err != nil {
		t.Fatal(err)
	}
	assertUnchanged()
	for _, suffix := range []string{".checked", ".version"} {
		if info, err := os.Lstat(filename + suffix); err != nil || !info.Mode().IsRegular() {
			t.Errorf("%s was not replaced with a regular file: %v", suffix, err)
		}
	}
	symlink(".checked")
	symlink(".version")
	disk := &memoryDisk{body: syntheticMMDB(t, c), version: version}
	db = location.NewLocalMaxMindDatabase(location.MaxMindConfig{LocalPath: filename, StorageDisk: disk})
	db.Path(t.Context())
	if disk.reads != 1 {
		t.Fatal("a symlink version matching the shared database suppressed refresh")
	}
	assertUnchanged()

	symlink(".lock")
	if err := db.Install(t.Context(), source); !errors.Is(err, location.ErrDatabaseInvalid) {
		t.Fatalf("symlink lock accepted: %v", err)
	}
	assertUnchanged()
	if err := os.Remove(filename + ".lock"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filename+".lock", 0700); err != nil {
		t.Fatal(err)
	}
	if err := db.Install(t.Context(), source); !errors.Is(err, location.ErrDatabaseInvalid) {
		t.Fatalf("directory lock accepted: %v", err)
	}
}
