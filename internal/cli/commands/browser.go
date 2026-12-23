package commands

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
)

func openBrowser(ctx context.Context, url string) error {
	if os.Getenv("SSH_CONNECTION") != "" {
		return errors.New("the browser would open on the remote machine")
	}
	name, args := "xdg-open", []string{url}
	switch runtime.GOOS {
	case "darwin":
		name = "open"
	case "windows":
		name, args = "rundll32", []string{"url.dll,FileProtocolHandler", url}
	}
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // G204: fixed programs, and a URL this command built
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
