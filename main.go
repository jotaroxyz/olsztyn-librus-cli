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
)

func main() {
	render.EnableConsole()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	deps := cli.Deps{
		Store:     session.DefaultStore(),
		Login:     browser.Login,
		NewClient: librus.NewClient,
	}
	os.Exit(cli.Run(ctx, os.Args[1:], deps))
}
