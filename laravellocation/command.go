package laravellocation

import (
	"context"
	"fmt"

	"github.com/bowerbird-si/laravel-go-location"
	laravel "go.laravel.com"
	"go.laravel.com/console"
)

type updateCommand struct{}

var _ laravel.Command = updateCommand{}

func (updateCommand) Name() string        { return "location:update" }
func (updateCommand) Description() string { return "Update the configured drivers." }

func (updateCommand) Run(ctx context.Context, out *console.Console) error {
	progress := func(name, status string) {
		switch status {
		case "updating":
			out.Line(fmt.Sprintf("Updating driver [%s]...", name))
		case "updated":
			out.Line(fmt.Sprintf("Successfully updated driver [%s].", name))
		}
	}
	resolver := From(ctx)
	if updater, ok := resolver.(interface {
		Update(context.Context, func(driverName, status string)) error
	}); ok {
		if err := updater.Update(ctx, progress); err != nil {
			return err
		}
	} else {
		for _, driver := range resolver.Drivers() {
			updatable, ok := driver.(location.Updatable)
			if !ok || nilValue(driver) {
				continue
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			name := driver.Name()
			progress(name, "updating")
			if err := updatable.Update(ctx); err != nil {
				return err
			}
			progress(name, "updated")
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	out.Line("All configured drivers have been updated.")
	return nil
}
