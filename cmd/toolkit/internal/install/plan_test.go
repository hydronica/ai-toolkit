package install

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/remote"
	"github.com/hydronica/trial"
)

func TestMakePlan(t *testing.T) {
	type input struct {
		Mode         string
		Prior        Snapshot
		RepairBin    bool
		Local        bool
		OffBranch    bool
		LeaveClone   bool // chdir to home so cwd is not the fixture clone
		ErrSubstring string
	}
	type expected struct {
		AssetsAction   string
		BinariesAction string
		SourceKind     string
		ErrSubstring   string
	}

	fn := func(in input) (expected, error) {
		home, restore, err := prepHome()
		if err != nil {
			return expected{}, err
		}
		defer restore()
		src, err := copyFixtureRepo(home, "ai-toolkit")
		if err != nil {
			return expected{}, err
		}
		if in.LeaveClone {
			restoreCwd := chdir(t, home)
			defer restoreCwd()
		} else {
			restoreCwd := chdir(t, src)
			defer restoreCwd()
		}
		silence := discardStdio(t)
		defer silence()

		if in.OffBranch {
			if err := runGitUpdate(src, "checkout", "-b", "feature"); err != nil {
				return expected{}, err
			}
		}

		if in.Prior.Commit != "" {
			if _, err := fabricateInstalledLayout(home, src, in.Mode, Snapshot{}); err != nil {
				return expected{}, err
			}
			if in.RepairBin {
				_ = os.Remove(filepath.Join(binTarget(), "cuse"))
			}
		}

		prior := in.Prior
		if prior.Commit == "SAME" {
			commit, version, err := sourceIdentity(src, "local", remote.Release{})
			if err != nil {
				return expected{}, err
			}
			prior.Commit = commit
			prior.Version = version
			prior.Source = "local"
			prior.SourceRoot = src
			if prior.Mode == "" {
				prior.Mode = in.Mode
			}
			if prior.Binaries == nil {
				prior.Binaries = map[string]string{}
				for _, name := range managedBinaries {
					prior.Binaries[name] = binaryInstalledVersion(binTarget(), name)
				}
			}
		}
		p, err := MakePlan(prior, offlineGitHub(), in.Local)
		if err != nil {
			if in.ErrSubstring != "" {
				if strings.Contains(err.Error(), in.ErrSubstring) {
					return expected{ErrSubstring: in.ErrSubstring}, nil
				}
				return expected{}, fmt.Errorf("got err %q want substring %q", err, in.ErrSubstring)
			}
			return expected{}, err
		}
		if in.ErrSubstring != "" {
			return expected{}, fmt.Errorf("expected error containing %q", in.ErrSubstring)
		}
		return expected{
			AssetsAction:   p.AssetsAction,
			BinariesAction: p.BinariesAction,
			SourceKind:     p.SourceKind,
		}, nil
	}

	cases := trial.Cases[input, expected]{
		"skip unchanged": {
			Input:    input{Mode: "link", Prior: Snapshot{Commit: "SAME", Mode: "link", Source: "local"}},
			Expected: expected{AssetsAction: "skip", BinariesAction: "skip", SourceKind: "local"},
		},
		"mode change in catalog reinstalls": {
			Input:    input{Mode: "link", Prior: Snapshot{Commit: "SAME", Mode: "copy", Source: "local"}},
			Expected: expected{AssetsAction: "repair", BinariesAction: "skip", SourceKind: "local"},
		},
		"repair missing binary": {
			Input:    input{Mode: "link", Prior: Snapshot{Commit: "SAME", Mode: "link", Source: "local"}, RepairBin: true},
			Expected: expected{AssetsAction: "repair", BinariesAction: "install", SourceKind: "local"},
		},
		"install when no prior": {
			Input:    input{Mode: "link", Prior: Snapshot{}},
			Expected: expected{AssetsAction: "install", BinariesAction: "install", SourceKind: "local"},
		},
		"local on feature branch": {
			Input:    input{Mode: "link", Prior: Snapshot{}, Local: true, OffBranch: true},
			Expected: expected{AssetsAction: "install", BinariesAction: "install", SourceKind: "local"},
		},
		"local requires clone": {
			Input:    input{Local: true, LeaveClone: true, ErrSubstring: "--local requires a local ai-toolkit clone"},
			Expected: expected{ErrSubstring: "--local requires a local ai-toolkit clone"},
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}
