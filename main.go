//go:build windows

package main

import (
	"context"
	"os"
	"os/signal"

	"librus/internal/browser"
	"librus/internal/cli"
	"librus/internal/librus"
	"librus/internal/render"
	"librus/internal/session"
	"librus/internal/uninstall"
	"librus/internal/update"
	"librus/internal/version"
)

func main() {
	render.EnableConsole()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	deps := cli.Deps{
		Store:     session.DefaultStore(),
		Login:     browser.Login,
		NewClient: librus.NewClient,
		Uninstall: uninstall.Run,
	}
	code := cli.Run(ctx, os.Args[1:], deps)
	if code != 130 && shouldCheckUpdate(os.Args[1:]) {
		update.Notify(ctx, version.Version, os.Stderr, update.DefaultCachePath())
	}
	os.Exit(code)
}

func shouldCheckUpdate(args []string) bool {
	if len(args) == 0 {
		return true
	}
	switch args[0] {
	case "help", "-h", "--help", "uninstall":
		return false
	}
	return true
}
