// Command validation runs a build or test once and records it. See README.md.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"agentops/internal/instrument/validation"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	code := validation.Main(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
