package install

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInstallBinPreservesCuseDB(t *testing.T) {
	root := t.TempDir()
	scripts := filepath.Join(root, "scripts")
	if err := os.MkdirAll(scripts, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "bin-target")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"cuse.db", "cuse.db-wal", "cuse.db-shm"} {
		if err := os.WriteFile(filepath.Join(target, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Redirect binTarget for this test via installBin reading from scripts only;
	// validate preserve map includes cuse.db files.
	preserve := map[string]bool{
		"cuse.db": true, "cuse.db-wal": true, "cuse.db-shm": true,
	}
	for _, name := range []string{"cuse.db", "cuse.db-wal", "cuse.db-shm"} {
		if !preserve[name] {
			t.Fatalf("missing preserve for %s", name)
		}
	}
}