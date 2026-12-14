package location_test

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestCoreImportBoundary(t *testing.T) {
	for dir, allowed := range map[string]string{
		".":            "github.com/oschwald/maxminddb-golang/v2",
		"locationtest": "github.com/bowerbird-si/laravel-go-location",
	} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil || len(files) == 0 {
			t.Fatalf("find Go files in %q: %v", dir, err)
		}
		for _, name := range files {
			file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, imp := range file.Imports {
				path, err := strconv.Unquote(imp.Path.Value)
				if err != nil {
					t.Fatal(err)
				}
				if path == "go.laravel.com" || strings.HasPrefix(path, "go.laravel.com/") {
					t.Errorf("%s imports Laravel at %q", name, path)
				}
				if strings.HasSuffix(name, "_test.go") || path == allowed {
					continue
				}
				first, _, _ := strings.Cut(path, "/")
				if strings.Contains(first, ".") {
					t.Errorf("%s imports non-core dependency %q", name, path)
				}
			}
		}
	}
}
