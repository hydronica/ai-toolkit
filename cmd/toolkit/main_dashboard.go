package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"

	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/catalog"
	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/dashboard"
	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/hooks"
)

const dashboardHelp = `toolkit dashboard — local Cursor usage dashboard

Usage:
  toolkit dashboard

Serves a local usage dashboard from ~/.cursor/ai-toolkit/cuse.db
(or CUSE_DB). Listens on 127.0.0.1; port comes from dashboard_port in
~/.cursor/ai-toolkit/catalog.json (default 8765). Prints a URL; click it
to open a browser. The since query param on / and /api/summary selects
the window: period, last-period, month, last-month, 7d, 30d, or 90d.

The controls row shows the last billing snapshot from cuse sync. Use
Update (sync icon) to refresh events and usage percents. Run toolkit hooks
install for per-chat attribution.
`

func runDashboard(rest []string) error {
	fs := flag.NewFlagSet("dashboard", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = func() { fmt.Fprint(os.Stderr, dashboardHelp) }
	if err := fs.Parse(rest); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	toolkitDir := catalog.DefaultToolkitDir()
	state, err := catalog.LoadState(toolkitDir)
	if err != nil {
		return err
	}
	return dashboard.Serve(ctx, dashboard.ServeOpts{
		DBPath: hooks.DefaultDBPath(),
		Port:   state.DashboardPort,
	})
}
