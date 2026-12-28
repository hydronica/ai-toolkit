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

### Billing summary options

- `-version` — Print version and exit
- `-debug` — Print raw API responses for troubleshooting
- `-browser firefox|chromium` — Browser for login. When unset, uses Firefox if installed, otherwise a Chromium-based browser (Chrome, Edge, Brave).

### Chat windows (toolkit hooks)

`toolkit update` (and `toolkit hooks install`) registers user-level `~/.cursor/hooks.json` entries that invoke `toolkit hook`. Cursor sends hook JSON to toolkit, which records conversation turn boundaries into `cuse.db`. Dashboard usage events do not include conversation IDs; correlation uses timestamps and models.

```bash
toolkit hooks install
toolkit hooks status
toolkit hooks uninstall
```

### Sync and import

```bash
cuse sync [--from YYYY-MM-DD] [--to YYYY-MM-DD] [--full] [--csv] [--db path]
cuse import /path/to/usage-export.csv [--db path]
```

`cuse sync` pulls per-event usage from the Cursor dashboard API (cookie auth, no Team API key). Incremental sync rewinds the watermark by 15 minutes to catch delayed billing rows.

### Reports

```bash
cuse models [--since 7d|30d|period|YYYY-MM-DD] [--until YYYY-MM-DD] [--workspace path] [--json]
cuse chats  [--since ...] [--workspace path] [--limit N] [--json]
cuse chat <conversation-id-prefix> [--json]
```

Reconciliation buckets (`exact`, `window_only`, `ambiguous`, `unattributed`) sum to 100% of synced charged spend for the selected window.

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