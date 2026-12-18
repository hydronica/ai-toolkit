package archive

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"

	"github.com/hydronica/trial"
)

func TestExtractTarGz(t *testing.T) {
	type input struct {
		member string
		body   string
	}
	fn := func(in input) (string, error) {
		dest := t.TempDir()
		archive := filepath.Join(t.TempDir(), "a.tar.gz")
		if err := writeTar(archive, in.member, in.body); err != nil {
			return "", err
		}
		err := ExtractTarGz(archive, dest)
		if err != nil {
			return err.Error(), nil
		}
		data, err := os.ReadFile(filepath.Join(dest, in.member))
		if err != nil {
			return "", err
		}
		return string(data), nil
	}
	cases := trial.Cases[input, string]{
		"extracts regular file": {
			Input:    input{member: "ok.txt", body: "hello"},
			Expected: "hello",
		},
		"rejects path escape": {
			Input:    input{member: "../escape.txt", body: "x"},
			Expected: "invalid tar member path: \"../escape.txt\"",
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}

func writeTar(path, name, body string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	defer gz.Close()
	tw := tar.NewWriter(gz)
	defer tw.Close()
	hdr := &tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	_, err = tw.Write([]byte(body))
	return err
}