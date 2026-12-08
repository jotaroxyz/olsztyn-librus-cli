//go:build windows

package main

import (
	"context"
	"io"
	"os"
	"os/signal"
	"time"

	"librus/internal/browser"
	"librus/internal/cli"
	"librus/internal/installation"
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
		Store:                session.DefaultStore(),
		Login:                browser.Login,
		LoginWithCredentials: browser.LoginWithCredentials,
		NewClient:            librus.NewCommandClient,
		Now:                  time.Now,
		Uninstall:            uninstall.Run,
		Update: func(ctx context.Context) (string, error) {
			return update.Run(ctx, version.Version)
		},
		NotifyUpdate: func(ctx context.Context, w io.Writer) {
			update.Notify(ctx, version.Version, w, update.DefaultCachePath())
		},
		CheckInstallConflict: installation.HasLegacyPathConflict,
		ConvertInstallation:  installation.Convert,
	}
	os.Exit(cli.Run(ctx, os.Args[1:], deps))
}
