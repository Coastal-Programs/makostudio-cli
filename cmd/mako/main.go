// Command mako works with Mako Studio from the command line.
package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"

	"github.com/jakeschepis/makostudio-cli/internal/cli"
	"github.com/jakeschepis/makostudio-cli/internal/cli/commands"
)

// Set at build time with -ldflags "-X main.version=v0.1.0".
var (
	version    = "dev"
	defaultURL = "https://my.makostudio.app"
)

const exitInterrupted = 130

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := cli.Execute(ctx, commands.NewApp(version, defaultURL), os.Args[1:])
	stop()
	switch {
	case errors.Is(err, context.Canceled):
		os.Exit(exitInterrupted)
	case err != nil:
		os.Exit(1)
	}
}
