// Command mako works with Mako Studio from the command line.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/Coastal-Programs/makostudio-cli/internal/cli"
	"github.com/Coastal-Programs/makostudio-cli/internal/cli/commands"
)

// Set at build time with -ldflags "-X main.version=v0.1.0".
var (
	version    = "dev"
	defaultURL = "https://my.makostudio.app"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := cli.Execute(ctx, commands.NewApp(version, defaultURL), os.Args[1:])
	stop()
	os.Exit(commands.ExitCode(err))
}
