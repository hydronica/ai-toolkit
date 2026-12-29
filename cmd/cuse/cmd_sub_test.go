package main

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/hydronica/trial"
)

func TestDispatchMovedReportCommands(t *testing.T) {
	fn := func(cmd string) (string, error) {
		handled, err := dispatchSubcommand([]string{cmd})
		if !handled {
			return "", nil
		}
		if err == nil {
			return "", nil
		}
		return err.Error(), nil
	}
	cases := trial.Cases[string, string]{
		"models": {Input: "models", Expected: "models moved to toolkit; run: toolkit dashboard"},
		"chats":  {Input: "chats", Expected: "chats moved to toolkit; run: toolkit dashboard"},
		"chat":   {Input: "chat", Expected: "chat moved to toolkit; run: toolkit dashboard"},
	}
	cmpFn := func(actual, expected interface{}) (bool, string) {
		got := actual.(string)
		want := expected.(string)
		if want == "" {
			return got == "", cmp.Diff(got, want)
		}
		if !strings.Contains(got, "toolkit dashboard") {
			return false, got
		}
		return got == want, cmp.Diff(got, want)
	}
	trial.New(fn, cases).Comparer(cmpFn).SubTest(t)
}