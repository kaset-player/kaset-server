package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/kaset-player/kaset-server/internal/version"
	"github.com/kaset-player/kaset-server/roomcmd"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	cmd := roomcmd.Serve("kaset-server")
	cmd.Version = version.Number
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	err := cmd.ExecuteContext(ctx)
	stop()
	if err != nil {
		_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "Hata:", err)
		os.Exit(1)
	}
}
