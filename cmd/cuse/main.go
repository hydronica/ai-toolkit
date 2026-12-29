package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"
)

var version = "dev"

var rootHelp = `cuse ` + version + ` — Cursor billing usage CLI

Usage:
  cuse <command> [flags]


Commands:
  sync     Pull dashboard usage events into cuse.db
  import   Load a local dashboard usage CSV into cuse.db

Per-model and per-chat spend: run toolkit dashboard (reads this database).

sync — fetch per-event usage from the dashboard API (cookie auth, no Team
API key), upsert into cuse.db, then recompute chat attributions.
Incremental sync starts from the last watermark, rewound 15 minutes.

  cuse sync [--from YYYY-MM-DD] [--to YYYY-MM-DD] [--full] [--csv] [--db path] [--debug]
  cuse import <file.csv> [--db path]

Chat windows (for associating usage events) come from toolkit hooks:
  toolkit hooks install | status | uninstall

Default flags:
  -version            Print version and exit
  -debug              Print raw API responses
  -browser firefox|chromium
                      Browser for login (default: Firefox if installed,
                      otherwise Chrome, Edge, or Brave)
  -h, -help           Show this help
`

// maxLoginAttempts bounds browser logins per run. A candidate Cursor rejects
// is retried once with a fresh sign-in; it is never persisted.
const maxLoginAttempts = 2

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "cuse: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	args := os.Args[1:]
	if len(args) > 0 {
		switch args[0] {
		case "-h", "-help", "--help", "help":
			fmt.Fprint(os.Stderr, rootHelp)
			return nil
		}
	}
	if handled, err := dispatchSubcommand(args); handled {
		return err
	}

	flag.Usage = func() { fmt.Fprint(os.Stderr, rootHelp) }
	showVersion := flag.Bool("version", false, "print version and exit")
	debug := flag.Bool("debug", false, "print raw API responses")
	browser := flag.String("browser", "", "browser for login: firefox or chromium (default: first installed)")
	flag.Parse()

	if *showVersion {
		fmt.Println(version)
		return nil
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	envPath := resolveEnvPath()

	// Load saved cookie from .env or environment.
	if err := loadEnvFile(envPath); err != nil {
		return err
	}

	cookie := os.Getenv("CURSOR_COOKIE")
	var rejectCookies []string

	// First attempt: try with whatever cookie we have (may be empty).
	if cookie != "" {
		result, err := fetchUsage(ctx, cookie, *debug)
		if err == nil {
			persistUsageSnapshot(result, time.Now())
			fmt.Print(result.Format(time.Now()))
			return nil
		}
		if !errors.Is(err, ErrAuthFailed) {
			return err
		}
		rejectCookies = appendRejectCookie(rejectCookies, cookie)
		// Delete the known-bad token now, before login, so a cancelled or
		// timed-out login does not leave it to be retried on the next run.
		if err := removeEnvKey(envPath, "CURSOR_COOKIE"); err != nil {
			fmt.Fprintf(os.Stderr, "warning: could not remove invalid cookie from %s: %v\n", envPath, err)
		}
		fmt.Fprintln(os.Stderr, "Cookie expired or invalid — starting browser login...")
	} else {
		fmt.Fprintln(os.Stderr, "No cookie found — starting browser login...")
	}

	for attempt := 1; ; attempt++ {
		session, err := runLogin(ctx, *browser, rejectCookies)
		if err != nil {
			return fmt.Errorf("login: %w", err)
		}

		rawCookie, err := session.WaitForCookie()
		session.Close()
		if err != nil {
			if errors.Is(err, ErrLoginBrowserClosed) {
				return fmt.Errorf("login cancelled: browser was closed before sign-in completed")
			}
			return fmt.Errorf("login: %w", err)
		}

		result, err := fetchUsage(ctx, rawCookie, *debug)
		if err != nil && errors.Is(err, ErrAuthFailed) {
			rejectCookies = appendRejectCookie(rejectCookies, rawCookie)
			if attempt >= maxLoginAttempts {
				return fmt.Errorf("login: Cursor rejected the sign-in token; it was not saved. Log out and back in at cursor.com, then run cuse again: %w", err)
			}
			fmt.Fprintln(os.Stderr, "Cursor rejected that sign-in token — opening the browser again; log out and back in at cursor.com to get a fresh token...")
			continue
		}

		// Persist only a token that passed validation, or one whose failure
		// was not auth (e.g. network), so a transient error does not force
		// another browser login. Auth failures never reach this save.
		if err := writeEnvKey(envPath, "CURSOR_COOKIE", rawCookie); err != nil {
			fmt.Fprintf(os.Stderr, "warning: could not save cookie to %s: %v\n", envPath, err)
		} else {
			fmt.Printf("Cookie saved to %s\n", envPath)
		}
		if err != nil {
			return fmt.Errorf("fetching usage after login: %w", err)
		}
		persistUsageSnapshot(result, time.Now())
		fmt.Print(result.Format(time.Now()))
		return nil
	}
}

// resolveEnvPath returns the path to .env in the same directory as the executable.
// The file may not exist yet; writeEnvKey will create it on first login.
func resolveEnvPath() string {
	exe, err := os.Executable()
	if err != nil {
		return ".env"
	}
	return filepath.Join(filepath.Dir(exe), ".env")
}

const periodDisplayLayout = "2006-01-02T15:04 MST"

// Format returns the billing usage report as a string.
func (r *UsageResult) Format(now time.Time) string {
	var b strings.Builder
	remaining, elapsedPct, hasPeriod := r.periodStats(now)
	r.writeHeader(&b, hasPeriod, remaining, elapsedPct)
	r.writeUsageSection(&b)
	b.WriteString("\n")
	r.writeSpendSection(&b)
	b.WriteString("\n")
	return b.String()
}

func (r *UsageResult) writeHeader(b *strings.Builder, hasPeriod bool, remaining time.Duration, elapsedPct float64) {
	fmt.Fprintln(b, "Cursor usage")
	fmt.Fprintln(b, "-------------")
	fmt.Fprintf(b, "Billing period:  %s → %s\n", formatPeriod(r.PeriodStart), formatPeriod(r.PeriodEnd))
	if hasPeriod {
		fmt.Fprintf(b, "Time remaining:  %s (%.1f%% elapsed)\n", formatTimeRemaining(remaining), elapsedPct)
	}
	if r.MembershipType != "" {
		planLine := r.MembershipType
		if r.LimitType == "team" {
			planLine += " (team limit)"
		}
		fmt.Fprintf(b, "Plan:            %s\n", planLine)
	}
}

func (r *UsageResult) writeUsageSection(b *strings.Builder) {
	switch r.UsageKind {
	case usageKindPlan:
		fmt.Fprintln(b, "Total usage:")
		fmt.Fprintf(b, "  API (named):   %.1f%%\n", r.APIPercent)
		fmt.Fprintf(b, "  Auto:          %.1f%%\n", r.AutoPercent)
		if r.RequestsLimit > 0 {
			used := r.requestUsed()
			pct := requestPercent(used, r.RequestsLimit)
			fmt.Fprintf(b, "  Requests:      %.1f%% (%.0f/%.0f)\n", pct, used, r.RequestsLimit)
		}
		if r.RequestsRemaining != nil {
			fmt.Fprintf(b, "  Remaining:     %.0f\n", *r.RequestsRemaining)
		}
	case usageKindOverall:
		used := r.requestUsed()
		fmt.Fprintln(b, "Total usage:")
		if r.RequestsLimit <= 0 {
			fmt.Fprintf(b, "  Spent:         %s\n", formatDollars(used))
			return
		}
		pct := requestPercent(used, r.RequestsLimit)
		fmt.Fprintf(b, "  Spent:         %s of %s (%.1f%%)\n",
			formatDollars(used), formatDollars(r.RequestsLimit), pct)
	}
}

func (r *UsageResult) writeSpendSection(b *strings.Builder) {
	showIndividual := r.UsageKind != usageKindOverall
	if showIndividual {
		r.writeIndividualOnDemand(b)
	}
	if r.Team != nil && r.Team.Enabled {
		if showIndividual {
			b.WriteString("\n")
		}
		heading := "Team on-demand:"
		if showIndividual {
			heading = "Team usage:"
		}
		r.Team.writeSpend(b, heading)
	}
}

func (r *UsageResult) writeIndividualOnDemand(b *strings.Builder) {
	if !r.OnDemandEnabled {
		fmt.Fprintln(b, "On-demand:       Disabled")
		return
	}
	fmt.Fprintf(b, "On-demand:       %s spent\n", formatDollars(r.OnDemandUsed))
}

func (t *TeamUsageInfo) writeSpend(b *strings.Builder, heading string) {
	if !t.Enabled {
		return
	}
	fmt.Fprintf(b, "%-17s%s spent\n", heading, formatDollars(t.Used))
	if t.Limit != nil {
		fmt.Fprintf(b, "  Limit:         %s\n", formatDollars(*t.Limit))
	}
	if t.Remaining != nil {
		fmt.Fprintf(b, "  Remaining:     %s\n", formatDollars(*t.Remaining))
	}
}

func formatPeriod(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return t.Local().Format(periodDisplayLayout)
}

// periodStats returns time until the billing period ends and the elapsed percentage.
func (r *UsageResult) periodStats(now time.Time) (remaining time.Duration, elapsedPct float64, ok bool) {
	if r.PeriodStart.IsZero() || r.PeriodEnd.IsZero() {
		return 0, 0, false
	}
	total := r.PeriodEnd.Sub(r.PeriodStart)
	if total <= 0 {
		return 0, 0, false
	}
	remaining = r.PeriodEnd.Sub(now)
	elapsed := now.Sub(r.PeriodStart)
	elapsedPct = math.Min(100, math.Max(0, (elapsed.Seconds()/total.Seconds())*100))
	return remaining, elapsedPct, true
}

// formatTimeRemaining formats the duration until the billing period ends.
func formatTimeRemaining(remaining time.Duration) string {
	if remaining <= 0 {
		return "0 min"
	}

	hours := remaining.Hours()
	if hours > 48 {
		days := int(math.Floor(hours / 24))
		if days == 1 {
			return "1 day"
		}
		return fmt.Sprintf("%d days", days)
	}

	if hours >= 12 {
		totalHours := int(math.Floor(hours))
		days := totalHours / 24
		remHours := totalHours % 24
		if days == 0 {
			if remHours == 1 {
				return "1 hr"
			}
			return fmt.Sprintf("%d hr", remHours)
		}
		dayWord := "days"
		if days == 1 {
			dayWord = "day"
		}
		if remHours == 0 {
			return fmt.Sprintf("%d %s", days, dayWord)
		}
		return fmt.Sprintf("%d %s %d hr", days, dayWord, remHours)
	}

	totalMinutes := int(math.Floor(remaining.Minutes()))
	hrs := totalMinutes / 60
	mins := totalMinutes % 60
	if hrs == 0 {
		if mins == 1 {
			return "1 min"
		}
		return fmt.Sprintf("%d min", mins)
	}
	if mins == 0 {
		if hrs == 1 {
			return "1 hr"
		}
		return fmt.Sprintf("%d hr", hrs)
	}
	if hrs == 1 {
		return fmt.Sprintf("1 hr %d min", mins)
	}
	return fmt.Sprintf("%d hr %d min", hrs, mins)
}

// requestUsed returns breakdown.total when present, otherwise plan.used.
func (r *UsageResult) requestUsed() float64 {
	if r.RequestsBreakdownTotal != nil {
		return *r.RequestsBreakdownTotal
	}
	return r.RequestsUsed
}

// requestPercent returns used/limit as a percentage without capping at 100.
func requestPercent(used, limit float64) float64 {
	if limit <= 0 {
		return 0
	}
	return (used / limit) * 100
}

// formatDollars formats a cent amount as a dollar string with thousands separators.
func formatDollars(cents float64) string {
	negative := cents < 0
	if negative {
		cents = -cents
	}
	rounded := int64(math.Round(cents))
	dollars := rounded / 100
	remainder := rounded % 100
	s := fmt.Sprintf("$%s.%02d", formatWithCommas(dollars), remainder)
	if negative {
		return "-" + s
	}
	return s
}

// formatWithCommas formats an integer with thousands separators.
func formatWithCommas(n int64) string {
	if n < 0 {
		return "-" + formatWithCommas(-n)
	}
	s := fmt.Sprintf("%d", n)
	if len(s) <= 3 {
		return s
	}
	var parts []string
	for len(s) > 3 {
		parts = append([]string{s[len(s)-3:]}, parts...)
		s = s[:len(s)-3]
	}
	if s != "" {
		parts = append([]string{s}, parts...)
	}
	return strings.Join(parts, ",")
}
