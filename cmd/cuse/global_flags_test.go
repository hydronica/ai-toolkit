package main

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/hydronica/trial"
)

func TestParseGlobalFlags(t *testing.T) {
	type expect struct {
		Debug   bool
		Browser string
		Rest    []string
	}
	fn := func(args []string) (expect, error) {
		g, rest, err := parseGlobalFlags(args)
		if err != nil {
			return expect{}, err
		}
		return expect{Debug: g.Debug, Browser: g.Browser, Rest: rest}, nil
	}
	cases := trial.Cases[[]string, expect]{
		"no flags sync": {
			Input:    []string{"sync", "-from", "2025-01-01"},
			Expected: expect{Rest: []string{"sync", "-from", "2025-01-01"}},
		},
		"debug before subcommand": {
			Input:    []string{"-debug", "sync"},
			Expected: expect{Debug: true, Rest: []string{"sync"}},
		},
		"browser before import": {
			Input:    []string{"-browser", "firefox", "import", "x.csv"},
			Expected: expect{Browser: "firefox", Rest: []string{"import", "x.csv"}},
		},
	}
	trial.New(fn, cases).Comparer(func(actual, expected interface{}) (bool, string) {
		got := actual.(expect)
		want := expected.(expect)
		return cmp.Equal(got, want), cmp.Diff(got, want)
	}).SubTest(t)
}