package install

import (
	"testing"

	"github.com/hydronica/trial"
)

func TestReleaseAssetName(t *testing.T) {
	fn := func(in struct{ bin, tag, plat string }) (string, error) {
		return releaseAssetName(in.bin, in.tag, in.plat), nil
	}
	cases := trial.Cases[struct{ bin, tag, plat string }, string]{
		"cuse online asset": {
			Input:    struct{ bin, tag, plat string }{"cuse", "v1.2.3", "darwin_arm64"},
			Expected: "cuse_1.2.3_darwin_arm64",
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}