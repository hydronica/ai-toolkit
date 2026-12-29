package store

import (
	"path/filepath"
	"testing"

	"github.com/hydronica/trial"
)

func TestSaveUsageSnapshot(t *testing.T) {
	type step struct {
		params UsageSnapshotParams
	}
	type expect struct {
		AutoSet bool
		Auto    float64
		APISet  bool
		API     float64
	}
	fn := func(steps []step) (expect, error) {
		path := filepath.Join(t.TempDir(), "cuse.db")
		s, err := Open(path)
		if err != nil {
			return expect{}, err
		}
		defer s.Close()
		for _, st := range steps {
			if err := s.SaveUsageSnapshot(st.params); err != nil {
				return expect{}, err
			}
		}
		snap, err := s.UsageSnapshot()
		if err != nil {
			return expect{}, err
		}
		out := expect{}
		if snap.AutoPercent != nil {
			out.AutoSet = true
			out.Auto = *snap.AutoPercent
		}
		if snap.APIPercent != nil {
			out.APISet = true
			out.API = *snap.APIPercent
		}
		return out, nil
	}
	auto40, api60 := 40.0, 60.0
	auto99 := 99.0
	cases := trial.Cases[[]step, expect]{
		"round trip percents": {
			Input: []step{{
				params: UsageSnapshotParams{
					PeriodStartMs: 1000,
					PeriodEndMs:   2000,
					FetchedAtMs:   1500,
					AutoPercent:   &auto40,
					APIPercent:    &api60,
				},
			}},
			Expected: expect{AutoSet: true, Auto: 40, APISet: true, API: 60},
		},
		"clear api clears stored value": {
			Input: []step{
				{params: UsageSnapshotParams{
					PeriodStartMs: 1, PeriodEndMs: 2, FetchedAtMs: 3,
					APIPercent: &auto99,
				}},
				{params: UsageSnapshotParams{
					PeriodStartMs: 1, PeriodEndMs: 2, FetchedAtMs: 3,
					APIPercent: nil,
				}},
			},
			Expected: expect{},
		},
		"zero auto is stored": {
			Input: []step{{
				params: UsageSnapshotParams{
					PeriodStartMs: 1, PeriodEndMs: 2, FetchedAtMs: 3,
					AutoPercent: func() *float64 { z := 0.0; return &z }(),
				},
			}},
			Expected: expect{AutoSet: true, Auto: 0},
		},
	}
	trial.New(fn, cases).SubTest(t)
}
