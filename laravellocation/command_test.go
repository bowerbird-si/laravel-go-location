package laravellocation_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/bowerbird-si/laravel-go-location"
	"github.com/bowerbird-si/laravel-go-location/laravellocation"
	"go.laravel.com/console"
)

type updatingDriver struct {
	staticDriver
	update func(context.Context) error
}

func (d updatingDriver) Update(ctx context.Context) error { return d.update(ctx) }

func TestUpdateCommand(t *testing.T) {
	updateErr := errors.New("update failed")
	const done = "All configured drivers have been updated.\n"
	for _, tc := range []struct {
		name    string
		custom  bool
		empty   bool
		err     error
		want    string
		updated []string
	}{
		{"manager", false, false, nil, "Updating driver [first]...\nSuccessfully updated driver [first].\nUpdating driver [last]...\nSuccessfully updated driver [last].\n" + done, []string{"first", "last"}},
		{"custom resolver", true, false, nil, "Updating driver [first]...\nSuccessfully updated driver [first].\nUpdating driver [last]...\nSuccessfully updated driver [last].\n" + done, []string{"first", "last"}},
		{"empty resolver", true, true, nil, done, nil},
		{"failed manager update", false, false, updateErr, "Updating driver [first]...\n", []string{"first"}},
		{"failed custom update", true, false, updateErr, "Updating driver [first]...\n", []string{"first"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var updated []string
			first := updatingDriver{staticDriver{"first"}, func(ctx context.Context) error {
				if laravellocation.From(ctx) == nil {
					t.Error("command context is missing the resolver")
				}
				updated = append(updated, "first")
				return tc.err
			}}
			last := updatingDriver{staticDriver{"last"}, func(context.Context) error {
				updated = append(updated, "last")
				return nil
			}}
			skip := staticDriver{"skip"}
			pkg := laravellocation.New(func(cfg *laravellocation.Config) {
				switch {
				case tc.empty:
					cfg.Resolver = testResolver{}
				case tc.custom:
					cfg.Resolver = testResolver{drivers: []location.Driver{first, skip, last}}
				default:
					cfg.Driver, cfg.Fallbacks = first.Name(), []string{skip.Name(), last.Name()}
					cfg.Drivers = map[string]location.Driver{first.Name(): first, skip.Name(): skip, last.Name(): last}
				}
			})
			app := openApp(t, appOptions(t, nil, pkg))
			var output bytes.Buffer
			err := app.Call(t.Context(), console.New(nil, &output, io.Discard), "location:update")
			if !errors.Is(err, tc.err) {
				t.Fatalf("command error = %v, want %v", err, tc.err)
			}
			if output.String() != tc.want || !slices.Equal(updated, tc.updated) {
				t.Fatalf("command output = %q, updated = %v", output.String(), updated)
			}
		})
	}
	app := openApp(t, appOptions(t, nil, laravellocation.New()))
	var output bytes.Buffer
	if err := app.Call(t.Context(), console.New(nil, &output, io.Discard), "location:update", "--help"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "Update the configured drivers.") {
		t.Fatalf("command help = %q", output.String())
	}
}
