package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hydronica/trial"
)

func TestRemoveEnvKey(t *testing.T) {
	fn := func(contents string) (string, error) {
		dir := t.TempDir()
		path := filepath.Join(dir, ".env")
		if contents != "<missing>" {
			if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
				return "", err
			}
		}
		if err := removeEnvKey(path, "CURSOR_COOKIE"); err != nil {
			return "", err
		}
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		return string(data), nil
	}
	cases := trial.Cases[string, string]{
		"removes invalid cookie and keeps other keys": {
			Input:    "CURSOR_COOKIE=\"old-token\"\nOTHER=keep\n",
			Expected: "OTHER=keep\n",
		},
		"removing the only key leaves no file content": {
			Input:    "CURSOR_COOKIE=old-token\n",
			Expected: "",
		},
		"missing file is a no-op": {
			Input:    "<missing>",
			Expected: "",
		},
	}
	trial.New(fn, cases).SubTest(t)
}
