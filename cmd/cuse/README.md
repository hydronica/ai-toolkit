# cuse

A CLI tool to check your Cursor billing usage and explore per-model and per-chat cost breakdowns locally.

## What it shows

Running `cuse` with no subcommand prints:

- Current billing period dates
- API (named model) usage percentage
- Auto-complete usage percentage
- Request usage (used/limit and percentage)
- Percentage of billing period elapsed (to help pace usage)
- On-demand spending (if enabled)

With toolkit hooks and `cuse sync` enabled, you can attribute dashboard usage events to individual chat windows and see model-level spend in SQLite (`~/.cursor/ai-toolkit/cuse.db`).

## Installation

### Pre-built binaries

Download the latest release for your platform from the [Releases](https://github.com/hydronica/AI-toolkit/releases) page.

### From source

```bash
make build cuse    # from repo root; builds to ~/.cursor/ai-toolkit/cuse by default
# or
go install cmd/cuse  # installs to $GOPATH/bin
```

## Usage

```bash
cuse
```

On first run (or when your session expires), cuse opens a dedicated browser window for you to log in at cursor.com. GPU acceleration is disabled by default for login. Closing that window before sign-in completes cancels login. After the cookie is saved to `.env`, cuse closes only the browser instance it opened.

`cuse -h` lists the same commands and flags.

### Billing summary options

- `-version` — Print version and exit
- `-debug` — Print raw API responses for troubleshooting
- `-browser firefox|chromium` — Browser for login. When unset, uses Firefox if installed, otherwise a Chromium-based browser (Chrome, Edge, Brave).
- `-h`, `-help` — Print command help (subcommands, flags, and what they do)

### Chat windows (toolkit hooks)

`toolkit update` (and `toolkit hooks install`) registers user-level `~/.cursor/hooks.json` entries that invoke `toolkit hook`. Cursor sends hook JSON to toolkit, which records conversation turn boundaries into `cuse.db`. Dashboard usage events do not include conversation IDs; events are matched to chats by overlapping conversation time. Events that do not match exactly one chat stay unattributed.

```bash
toolkit hooks install
toolkit hooks status
toolkit hooks uninstall
```

### Sync and import

`cuse sync` pulls per-event usage from the Cursor dashboard API (cookie auth, no Team API key) into `~/.cursor/ai-toolkit/cuse.db`, refreshes the billing usage snapshot (period and Auto/API percents) in the same database, then associates events to hook-captured chats by overlapping conversation time. Events that do not fall in exactly one chat stay unattributed. Incremental sync starts from the last stored watermark, rewound by 15 minutes so delayed billing rows still appear.

```bash
cuse [-debug] sync [--from YYYY-MM-DD] [--to YYYY-MM-DD] [--csv] [--db path]
```

- `-debug` — Global flag (before `sync`). Print raw API responses.
- `--from YYYY-MM-DD` — Start of the fetch window. Default: stored watermark minus 15 minutes, or all time on first sync when omitted.
- `--to YYYY-MM-DD` — End of the fetch window. Default: now.
- `--csv` — Download the dashboard CSV export instead of the filtered events API.
- `--db path` — SQLite path. Default: `CUSE_DB` or `~/.cursor/ai-toolkit/cuse.db`.

`cuse import` loads a local dashboard CSV the same way, without calling the API.

```bash
cuse import /path/to/usage-export.csv [--db path]
```

### Usage dashboard

After `cuse sync`, open the local dashboard:

```bash
toolkit dashboard
```

The command prints a URL (default `http://127.0.0.1:8765/`; set `dashboard_port` in `~/.cursor/ai-toolkit/catalog.json` to change it). The controls row shows the last billing snapshot (period, time remaining, SpaceXSI / Auto %, External / API %) after `cuse sync`. The **Update** control (sync icon, top right) runs `cuse sync` in the background to refresh events and usage percents. The `since` query param on that page and on `/api/summary` selects the window (`period`, `last-period`, `month`, `last-month`, `7d`, `30d`, `90d`). Billing-period filters use the cycle dates stored by `cuse sync`. Install `toolkit hooks` for per-chat attribution.

### Environment

- `CUSE_DB` — Override SQLite path (default `~/.cursor/ai-toolkit/cuse.db`)
- `CUSE_NO_PROMPT_TITLE=1` — Do not store prompt previews as chat titles from toolkit hooks

Example billing output:

```
Cursor usage
-------------
Billing period:  2026-05-01 → 2026-06-01
Total usage:
  API (named):   42.3%
  Auto:          15.7%
  Requests:      56.2% (1124/2000)

On-demand:       $2,000.00 spent
```