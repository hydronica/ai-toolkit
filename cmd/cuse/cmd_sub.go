package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/hydronica/ai-toolkit/cmd/cuse/internal/correlate"
	"github.com/hydronica/ai-toolkit/cmd/cuse/internal/dashboard"
	hookpkg "github.com/hydronica/ai-toolkit/cmd/cuse/internal/hooks"
	"github.com/hydronica/ai-toolkit/cmd/cuse/internal/report"
	"github.com/hydronica/ai-toolkit/cmd/cuse/internal/store"
)

const syncOverlapMs = 15 * 60 * 1000

func dispatchSubcommand(args []string) (bool, error) {
	if len(args) == 0 {
		return false, nil
	}
	switch args[0] {
	case "hook":
		return true, runHookCmd(args[1:])
	case "hooks":
		return true, runHooksCmd(args[1:])
	case "sync":
		return true, runSyncCmd(args[1:])
	case "import":
		return true, runImportCmd(args[1:])
	case "models":
		return true, runModelsCmd(args[1:])
	case "chats":
		return true, runChatsCmd(args[1:])
	case "chat":
		return true, runChatCmd(args[1:])
	default:
		return false, nil
	}
}

func runHookCmd(args []string) error {
	_ = flag.NewFlagSet("hook", flag.ContinueOnError).Parse(args)
	dbPath := store.DefaultDBPath()
	st, err := store.Open(dbPath)
	if err != nil {
		// Fail open for Cursor.
		fmt.Print(`{}`)
		return nil
	}
	defer st.Close()
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		fmt.Print(`{}`)
		return nil
	}
	h := &hookpkg.Handler{Store: st}
	out, _ := h.Run(data)
	fmt.Print(string(out))
	return nil
}

func runHooksCmd(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: cuse hooks install|uninstall|status")
	}
	path := hookpkg.DefaultHooksPath()
	cmdPath, err := hookpkg.ResolveHookCommand()
	if err != nil {
		return err
	}
	switch args[0] {
	case "install":
		if err := hookpkg.InstallHooks(path, cmdPath); err != nil {
			return err
		}
		fmt.Printf("Installed cuse hooks in %s\n", path)
		return nil
	case "uninstall":
		if err := hookpkg.UninstallHooks(path); err != nil {
			return err
		}
		fmt.Printf("Removed cuse hooks from %s\n", path)
		return nil
	case "status":
		ok, err := hookpkg.HooksStatus(path)
		if err != nil {
			return err
		}
		if ok {
			fmt.Println("cuse hooks: installed")
		} else {
			fmt.Println("cuse hooks: not fully installed (run: cuse hooks install)")
		}
		return nil
	default:
		return fmt.Errorf("unknown hooks subcommand: %s", args[0])
	}
}

func runSyncCmd(args []string) error {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	var dbPath, fromStr, toStr string
	var full, useCSV, debug bool
	fs.StringVar(&dbPath, "db", "", "sqlite database path")
	fs.StringVar(&fromStr, "from", "", "start date YYYY-MM-DD")
	fs.StringVar(&toStr, "to", "", "end date YYYY-MM-DD")
	fs.BoolVar(&full, "full", false, "ignore watermark and sync from --from or all time")
	fs.BoolVar(&useCSV, "csv", false, "download CSV export instead of filtered events API")
	fs.BoolVar(&debug, "debug", false, "print API debug")
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	ctx := context.Background()
	cookie, err := ensureCookie(ctx, "", debug)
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
	startMs, endMs, err := parseRange(fromStr, toStr, 0, 0)
	if err != nil {
		return err
	}
	if !full {
		if wm, ok, _ := st.GetSyncState("watermark_ms"); ok && wm != "" {
			if v, err := strconv.ParseInt(wm, 10, 64); err == nil && startMs == 0 {
				startMs = v - syncOverlapMs
				if startMs < 0 {
					startMs = 0
				}
			}
		}
	}
	client := &dashboard.Client{Debug: debug}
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

func runModelsCmd(args []string) error {
	fs := flag.NewFlagSet("models", flag.ContinueOnError)
	var dbPath, since, until, workspace string
	var jsonOut bool
	fs.StringVar(&dbPath, "db", "", "sqlite database path")
	fs.StringVar(&since, "since", "30d", "7d|30d|period|YYYY-MM-DD")
	fs.StringVar(&until, "until", "", "end YYYY-MM-DD")
	fs.StringVar(&workspace, "workspace", "", "filter by workspace root")
	fs.BoolVar(&jsonOut, "json", false, "JSON output")
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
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
	startMs, endMs, err := parseSinceUntil(context.Background(), since, until, false, dbPath)
	if err != nil {
		return err
	}
	var convFilter map[string]bool
	if workspace != "" {
		convFilter, err = st.ConversationIDsForWorkspace(workspace)
		if err != nil {
			return err
		}
	}
	rows, err := st.ModelRollup(startMs, endMs, convFilter)
	if err != nil {
		return err
	}
	fmt.Print(report.FormatModels(rows, jsonOut))
	return nil
}

func runChatsCmd(args []string) error {
	fs := flag.NewFlagSet("chats", flag.ContinueOnError)
	var dbPath, since, until, workspace string
	var limit int
	var jsonOut bool
	fs.StringVar(&dbPath, "db", "", "sqlite database path")
	fs.StringVar(&since, "since", "30d", "7d|30d|period|YYYY-MM-DD")
	fs.StringVar(&until, "until", "", "end YYYY-MM-DD")
	fs.StringVar(&workspace, "workspace", "", "filter by workspace root")
	fs.IntVar(&limit, "limit", 50, "max chats")
	fs.BoolVar(&jsonOut, "json", false, "JSON output")
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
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
	startMs, endMs, err := parseSinceUntil(context.Background(), since, until, false, dbPath)
	if err != nil {
		return err
	}
	chats, err := st.ConversationsInRange(startMs, endMs, workspace, limit)
	if err != nil {
		return err
	}
	recon, err := st.ReconciliationTotals(startMs, endMs)
	if err != nil {
		return err
	}
	fmt.Print(report.FormatChats(chats, recon, jsonOut))
	return nil
}

func runChatCmd(args []string) error {
	fs := flag.NewFlagSet("chat", flag.ContinueOnError)
	var dbPath, since, until string
	var jsonOut bool
	fs.StringVar(&dbPath, "db", "", "sqlite database path")
	fs.StringVar(&since, "since", "30d", "7d|30d|period|YYYY-MM-DD")
	fs.StringVar(&until, "until", "", "end YYYY-MM-DD")
	fs.BoolVar(&jsonOut, "json", false, "JSON output")
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: cuse chat <id-prefix> [flags]")
	}
	if dbPath == "" {
		dbPath = store.DefaultDBPath()
	}
	st, err := store.Open(dbPath)
	if err != nil {
		return err
	}
	defer st.Close()
	id, err := st.FindConversationByPrefix(fs.Arg(0))
	if err != nil {
		return err
	}
	conv, err := st.GetConversation(id)
	if err != nil {
		return err
	}
	turns, err := st.TurnsForConversation(id)
	if err != nil {
		return err
	}
	startMs, endMs, err := parseSinceUntil(context.Background(), since, until, false, dbPath)
	if err != nil {
		return err
	}
	filter := map[string]bool{id: true}
	models, err := st.ModelRollup(startMs, endMs, filter)
	if err != nil {
		return err
	}
	fmt.Print(report.FormatChat(report.ChatDetail{
		Conversation: conv,
		Turns:        turns,
		Models:       models,
	}, jsonOut))
	return nil
}

func ensureCookie(ctx context.Context, browser string, debug bool) (string, error) {
	envPath := resolveEnvPath()
	if err := loadEnvFile(envPath); err != nil {
		return "", err
	}
	cookie := os.Getenv("CURSOR_COOKIE")
	if cookie != "" {
		_, usageErr := fetchUsage(ctx, cookie, debug)
		if usageErr == nil {
			return cookie, nil
		}
		if !errors.Is(usageErr, ErrAuthFailed) {
			return "", usageErr
		}
	}
	session, err := runLogin(ctx, browser, nil)
	if err != nil {
		return "", err
	}
	rawCookie, err := session.WaitForCookie()
	session.Close()
	if err != nil {
		return "", err
	}
	_ = writeEnvKey(envPath, "CURSOR_COOKIE", rawCookie)
	return rawCookie, nil
}

func parseSinceUntil(ctx context.Context, since, until string, debug bool, dbPath string) (int64, int64, error) {
	var periodStart, periodEnd int64
	if strings.EqualFold(since, "period") {
		cookie, err := ensureCookie(ctx, "", debug)
		if err == nil {
			if res, err := fetchUsage(ctx, cookie, false); err == nil {
				if !res.PeriodStart.IsZero() {
					periodStart = res.PeriodStart.UnixMilli()
				}
				if !res.PeriodEnd.IsZero() {
					periodEnd = res.PeriodEnd.UnixMilli()
				}
			}
		}
	}
	return parseRange(since, until, periodStart, periodEnd)
}

func parseRange(since, until string, periodStart, periodEnd int64) (startMs, endMs int64, err error) {
	now := time.Now()
	endMs = now.UnixMilli()
	if until != "" {
		t, err := time.Parse("2006-01-02", until)
		if err != nil {
			return 0, 0, fmt.Errorf("parse --until: %w", err)
		}
		endMs = t.Add(24*time.Hour - time.Millisecond).UnixMilli()
	}
	switch {
	case since == "" || since == "30d":
		startMs = now.Add(-30 * 24 * time.Hour).UnixMilli()
	case since == "7d":
		startMs = now.Add(-7 * 24 * time.Hour).UnixMilli()
	case strings.EqualFold(since, "period"):
		if periodStart == 0 {
			startMs = now.Add(-30 * 24 * time.Hour).UnixMilli()
		} else {
			startMs = periodStart
		}
		if periodEnd > 0 && until == "" {
			endMs = periodEnd
		}
	default:
		t, err := time.Parse("2006-01-02", since)
		if err != nil {
			return 0, 0, fmt.Errorf("parse --since: %w", err)
		}
		startMs = t.UnixMilli()
	}
	return startMs, endMs, nil
}