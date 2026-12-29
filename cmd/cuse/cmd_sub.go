package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/hydronica/ai-toolkit/cmd/cuse/internal/correlate"
	"github.com/hydronica/ai-toolkit/cmd/cuse/internal/dashboard"
	"github.com/hydronica/ai-toolkit/cmd/cuse/internal/store"
)

const syncOverlapMs = 15 * 60 * 1000

func dispatchSubcommand(args []string, globals globalFlags) (bool, error) {
	if len(args) == 0 {
		return false, nil
	}
	switch args[0] {
	case "hook":
		// Leftover ~/.cursor/hooks.json may still invoke `cuse hook` until
		// toolkit update rewrites the command. Fail-open with valid JSON.
		fmt.Print(`{}`)
		return true, nil
	case "hooks":
		return true, fmt.Errorf("hooks moved to toolkit; run: toolkit hooks install")
	case "models", "chats", "chat":
		return true, fmt.Errorf("%s moved to toolkit; run: toolkit dashboard", args[0])
	case "sync":
		return true, runSyncCmd(args[1:], globals)
	case "import":
		return true, runImportCmd(args[1:])
	default:
		return false, nil
	}
}

func runSyncCmd(args []string, globals globalFlags) error {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = func() {
		fmt.Fprint(os.Stderr, `cuse sync — pull dashboard usage events into cuse.db

Fetches per-event usage (cookie auth, no Team API key), upserts rows,
refreshes the billing usage snapshot in the database, and recomputes chat
attributions. Incremental sync starts from the last watermark, rewound
15 minutes when --from is omitted.

Usage:
  cuse [-debug] sync [--from YYYY-MM-DD] [--to YYYY-MM-DD] [--csv] [--db path]

`)
		fs.PrintDefaults()
	}
	var dbPath, fromStr, toStr string
	var useCSV bool
	fs.StringVar(&dbPath, "db", "", "sqlite database path")
	fs.StringVar(&fromStr, "from", "", "start date YYYY-MM-DD")
	fs.StringVar(&toStr, "to", "", "end date YYYY-MM-DD")
	fs.BoolVar(&useCSV, "csv", false, "download CSV export instead of filtered events API")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	ctx := context.Background()
	cookie, err := ensureCookie(ctx, globals.Browser, globals.Debug)
	if err != nil {
		return err
	}
	if dbPath == "" {
		dbPath = store.DefaultDBPath()
	}
	st, err := store.Open(dbPath)
	if err != nil {
		return err
	}
	defer st.Close()
	var watermarkMs int64
	hasWatermark := false
	if wm, ok, _ := st.GetSyncState("watermark_ms"); ok && wm != "" {
		if v, err := strconv.ParseInt(wm, 10, 64); err == nil {
			watermarkMs = v
			hasWatermark = true
		}
	}
	startMs, endMs, err := parseSyncRange(fromStr, toStr, watermarkMs, hasWatermark)
	if err != nil {
		return err
	}
	client := &dashboard.Client{Debug: globals.Debug}
	var events []store.UsageEvent
	if useCSV {
		events, err = client.FetchUsageCSV(ctx, cookie)
	} else {
		events, err = client.FetchAllFilteredEvents(ctx, cookie, startMs, endMs, 500)
	}
	if err != nil {
		return err
	}
	var inserted int
	var maxTs int64
	for _, e := range events {
		if startMs > 0 && e.TimestampMs < startMs {
			continue
		}
		if endMs > 0 && e.TimestampMs > endMs {
			continue
		}
		ok, err := st.UpsertUsageEvent(e)
		if err != nil {
			return err
		}
		if ok {
			inserted++
		}
		if e.TimestampMs > maxTs {
			maxTs = e.TimestampMs
		}
	}
	if maxTs > 0 {
		_ = st.SetSyncState("watermark_ms", fmt.Sprintf("%d", maxTs))
	}
	result, err := fetchUsage(ctx, cookie, globals.Debug)
	if err != nil {
		return fmt.Errorf("fetch usage summary: %w", err)
	}
	if err := saveUsageSnapshotToStore(st, result, time.Now()); err != nil {
		return fmt.Errorf("save usage snapshot: %w", err)
	}
	if err := correlate.Run(st, correlate.DefaultOptions()); err != nil {
		return err
	}
	fmt.Printf("Synced %d new events (%d fetched)\n", inserted, len(events))
	return nil
}

func runImportCmd(args []string) error {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	var dbPath string
	fs.StringVar(&dbPath, "db", "", "sqlite database path")
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: cuse import <file.csv> [--db path]")
	}
	if dbPath == "" {
		dbPath = store.DefaultDBPath()
	}
	st, err := store.Open(dbPath)
	if err != nil {
		return err
	}
	defer st.Close()
	events, err := dashboard.ParseUsageCSVFile(fs.Arg(0))
	if err != nil {
		return err
	}
	var inserted int
	for _, e := range events {
		ok, err := st.UpsertUsageEvent(e)
		if err != nil {
			return err
		}
		if ok {
			inserted++
		}
	}
	if err := correlate.Run(st, correlate.DefaultOptions()); err != nil {
		return err
	}
	fmt.Printf("Imported %d new events (%d rows)\n", inserted, len(events))
	return nil
}

func ensureCookie(ctx context.Context, browser string, debug bool) (string, error) {
	envPath := resolveEnvPath()
	if err := loadEnvFile(envPath); err != nil {
		return "", err
	}
	cookie := os.Getenv("CURSOR_COOKIE")
	var rejectCookies []string
	if cookie != "" {
		_, usageErr := fetchUsage(ctx, cookie, debug)
		if usageErr == nil {
			return cookie, nil
		}
		if !errors.Is(usageErr, ErrAuthFailed) {
			return "", usageErr
		}
		rejectCookies = appendRejectCookie(rejectCookies, cookie)
		// Delete the known-bad token now, before login, so a cancelled or
		// timed-out login does not leave it to be retried on the next run.
		if err := removeEnvKey(envPath, "CURSOR_COOKIE"); err != nil {
			fmt.Fprintf(os.Stderr, "warning: could not remove invalid cookie from %s: %v\n", envPath, err)
		}
	}
	validate := func(ctx context.Context, cookie string) (*UsageResult, error) {
		return fetchUsage(ctx, cookie, debug)
	}
	cookie, _, err := loginAndValidateCookie(ctx, browser, validate, envPath, rejectCookies)
	if err != nil {
		return "", err
	}
	return cookie, nil
}

func saveUsageSnapshotToStore(st *store.Store, result *UsageResult, fetchedAt time.Time) error {
	if st == nil || result == nil {
		return nil
	}
	auto, api := result.SnapshotPercents()
	var startMs, endMs int64
	if !result.PeriodStart.IsZero() {
		startMs = result.PeriodStart.UnixMilli()
		endMs = result.PeriodEnd.UnixMilli()
	}
	return st.SaveUsageSnapshot(store.UsageSnapshotParams{
		PeriodStartMs: startMs,
		PeriodEndMs:   endMs,
		FetchedAtMs:   fetchedAt.UnixMilli(),
		AutoPercent:   auto,
		APIPercent:    api,
	})
}

func persistUsageSnapshot(result *UsageResult, fetchedAt time.Time) {
	st, err := store.Open(store.DefaultDBPath())
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: could not open database for usage snapshot: %v\n", err)
		return
	}
	defer st.Close()
	if err := saveUsageSnapshotToStore(st, result, fetchedAt); err != nil {
		fmt.Fprintf(os.Stderr, "warning: could not save usage snapshot: %v\n", err)
	}
}

// parseSyncRange returns millisecond bounds for sync. When fromStr is empty,
// start is the watermark minus syncOverlapMs, or zero when no watermark exists.
func parseSyncRange(fromStr, toStr string, watermarkMs int64, hasWatermark bool) (startMs, endMs int64, err error) {
	now := time.Now()
	endMs = now.UnixMilli()
	if toStr != "" {
		t, err := time.Parse("2006-01-02", toStr)
		if err != nil {
			return 0, 0, fmt.Errorf("parse --to: %w", err)
		}
		endMs = t.Add(24*time.Hour - time.Millisecond).UnixMilli()
	}
	if fromStr != "" {
		t, err := time.Parse("2006-01-02", fromStr)
		if err != nil {
			return 0, 0, fmt.Errorf("parse --from: %w", err)
		}
		startMs = t.UnixMilli()
		return startMs, endMs, nil
	}
	startMs = 0
	if hasWatermark {
		startMs = watermarkMs - syncOverlapMs
		if startMs < 0 {
			startMs = 0
		}
	}
	return startMs, endMs, nil
}
