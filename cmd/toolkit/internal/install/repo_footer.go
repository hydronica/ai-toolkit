package install

import (
	"fmt"
	"io"
	"strings"
)

func repoStatusHint(st RepoStatus) string {
	switch st.Kind {
	case RepoDirty:
		return "dirty — run toolkit update --local"
	case RepoWrongBranch:
		return "wrong-branch — run toolkit update --local"
	case RepoMissing:
		return "missing-source — run toolkit update --yes"
	default:
		return ""
	}
}

// writeRepoFooter prints optional clone path and status (indented like the update plan).
func writeRepoFooter(w io.Writer, cloneRoot string, st RepoStatus) {
	if cloneRoot == "" && st.Kind == RepoOK {
		return
	}
	pal := paletteFor(w)
	if cloneRoot != "" {
		fmt.Fprintf(w, "  Clone:    %s\n", cloneRoot)
	}
	if hint := repoStatusHint(st); hint != "" {
		word, rest, found := strings.Cut(hint, " — ")
		if !found {
			fmt.Fprintf(w, "  Status:   %s\n", pal.statusColor(word, true))
		} else {
			fmt.Fprintf(w, "  Status:   %s — %s\n", pal.statusColor(word, true), rest)
		}
	}
}