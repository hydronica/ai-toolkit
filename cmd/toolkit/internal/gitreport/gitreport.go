package gitreport

import (
	"fmt"
	"io"
	"os"
	"strings"
)

// Printer writes human-readable report sections.
type Printer struct {
	Out io.Writer
	Err io.Writer
}

func (p Printer) section(title string) {
	if p.Out == nil {
		return
	}
	fmt.Fprintln(p.Out)
	fmt.Fprintf(p.Out, "=== %s ===\n", title)
}

func (p Printer) warnf(format string, args ...any) {
	if p.Err == nil {
		return
	}
	fmt.Fprintf(p.Err, format, args...)
}

func (p Printer) printf(format string, args ...any) {
	if p.Out == nil {
		return
	}
	fmt.Fprintf(p.Out, format, args...)
}

func (p Printer) linef(format string, args ...any) {
	p.printf(format, args...)
}

func (p Printer) println(s string) {
	if p.Out == nil {
		return
	}
	fmt.Fprintln(p.Out, s)
}

// EnvPRBase reads PR_BASE from the environment.
func EnvPRBase() string {
	return os.Getenv("PR_BASE")
}

func warnGitHubSkipped(p Printer) {
	p.warnf("Warning: no GitHub token (set GH_PAT, GH_TOKEN, or GITHUB_TOKEN; or run gh auth login). GitHub metadata skipped.\n")
}

func printGitHubAuthStatus(p Printer, api *Client, userErr error) {
	if api == nil {
		p.println("○ GitHub metadata skipped (no token)")
		return
	}
	if userErr == nil {
		p.println("✓ GitHub API authenticated")
		return
	}
	lower := strings.ToLower(userErr.Error())
	switch {
	case strings.Contains(lower, "network") || strings.Contains(lower, "connection") ||
		strings.Contains(lower, "timeout") || strings.Contains(lower, "unreachable"):
		p.println("✗ GitHub API unreachable (network blocked or offline)")
		p.println("  Note: If running in Cursor sandbox, use required_permissions: [\"full_network\"]")
	case strings.Contains(lower, "401") || strings.Contains(lower, "403") ||
		strings.Contains(lower, "bad credentials"):
		p.println("✗ GitHub token rejected (check GH_PAT / gh auth login)")
	default:
		p.println("✗ GitHub API check failed")
	}
}

func printBranchGitHubContext(p Printer, api *Client, ghAuth bool, hasPR, truncated bool, remoteN, localN int) {
	if api == nil {
		p.println("GitHub API:     no token (PR/protected metadata skipped)")
	} else if ghAuth {
		p.println("GitHub API:     authenticated")
	} else {
		p.println("GitHub API:     token present but API check failed")
	}
	if !hasPR {
		p.println("PR data:        unavailable — orphan +10 scoring disabled")
	}
	if truncated {
		p.println("PR data:        truncated at 500 PRs")
	}
	p.printf("Remote heads:   %d\n", remoteN)
	p.printf("Local heads:    %d\n", localN)
}