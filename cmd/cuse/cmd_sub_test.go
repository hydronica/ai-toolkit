package main

import (
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/hydronica/trial"
)

func TestDispatchMovedReportCommands(t *testing.T) {
	fn := func(cmd string) (string, error) {
		handled, err := dispatchSubcommand([]string{cmd}, globalFlags{})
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

func TestParseSyncRange(t *testing.T) {
	june1, _ := time.Parse("2006-01-02", "2025-06-01")
	june2End := func() time.Time {
		t, _ := time.Parse("2006-01-02", "2025-06-02")
		return t.Add(24*time.Hour - time.Millisecond)
	}()
	type expect struct {
		Start int64
		End   int64
	}
	fn := func(in struct {
		From       string
		To         string
		Watermark  int64
		HasWM      bool
	}) (expect, error) {
		start, end, err := parseSyncRange(in.From, in.To, in.Watermark, in.HasWM)
		if err != nil {
			return expect{}, err
		}
		return expect{Start: start, End: end}, nil
	}
	cases := trial.Cases[struct {
		From      string
		To        string
		Watermark int64
		HasWM     bool
	}, expect]{
		"explicit from to": {
			Input: struct {
				From      string
				To        string
				Watermark int64
				HasWM     bool
			}{From: "2025-06-01", To: "2025-06-02"},
			Expected: expect{Start: june1.UnixMilli(), End: june2End.UnixMilli()},
		},
		"watermark overlap": {
			Input: struct {
				From      string
				To        string
				Watermark int64
				HasWM     bool
			}{Watermark: 1_000_000, HasWM: true},
			Expected: expect{Start: 1_000_000 - syncOverlapMs},
		},
	}
	cmpEnd := func(actual, expected interface{}) (bool, string) {
		got := actual.(expect)
		want := expected.(expect)
		if want.End == 0 {
			want.End = got.End
		}
		return cmp.Equal(got, want), cmp.Diff(got, want)
	}
	trial.New(fn, cases).Comparer(cmpEnd).SubTest(t)
}