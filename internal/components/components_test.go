package components

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestWorkingDirectoryCannotInjectAWorker(t *testing.T) {
	t.Setenv("FRAMELY_COMPONENTS_DIR", "")
	for _, ending := range []string{"\n", "\r\n"} {
		t.Run(ending, func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			t.Setenv("SCREENPIN_COMPONENTS_DIR", "")
			if err := os.WriteFile("go.mod", []byte("module github.com/wildalley/framely"+ending+ending+"go 1.27.3"+ending), 0600); err != nil {
				t.Fatal(err)
			}
			name := "screenpin-test-component"
			file := name
			if runtime.GOOS == "windows" {
				file += ".exe"
			}
			worker := filepath.Join(root, "resources", runtime.GOOS+"-"+runtime.GOARCH, "workers", file)
			if err := os.MkdirAll(filepath.Dir(worker), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(worker, nil, 0700); err != nil {
				t.Fatal(err)
			}
			if got, err := Find(name); err == nil {
				t.Fatalf("loaded untrusted cwd component: %q", got)
			}
			t.Setenv("SCREENPIN_COMPONENTS_DIR", filepath.Dir(worker))
			if got, err := Find(name); err != nil || got != worker {
				t.Fatalf("Find() = %q, %v; want %q", got, err, worker)
			}
		})
	}
}

func TestExplicitRootAndNamesAreValidated(t *testing.T) {
	t.Setenv("FRAMELY_COMPONENTS_DIR", "")
	for _, root := range []string{".", "relative/workers"} {
		t.Setenv("SCREENPIN_COMPONENTS_DIR", root)
		if _, err := Find("framely-ocr"); err == nil {
			t.Fatal("relative override accepted")
		}
	}
	t.Setenv("SCREENPIN_COMPONENTS_DIR", t.TempDir())
	if _, err := Find("framely-ocr"); err == nil {
		t.Fatal("missing explicit worker fell back to installed OCR")
	}
	for _, name := range []string{"", ".", "..", "../framely-ocr", `..\framely-ocr`, "/framely-ocr"} {
		if _, err := Find(name); err == nil {
			t.Fatalf("unsafe name %q", name)
		}
	}
}

func TestRejectsWorldWritableWorkerOnUnix(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission bits check")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	worker := filepath.Join(dir, "framely-test-worker")
	if err := os.WriteFile(worker, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(worker, 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := findIn("framely-test-worker", []string{dir}, true); err == nil {
		t.Fatal("accepted world-writable worker binary")
	}
	if err := os.Chmod(worker, 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := findIn("framely-test-worker", []string{dir}, true); err != nil || got != worker {
		t.Fatalf("safe worker rejected: %q, %v", got, err)
	}

	// A world-writable parent directory without sticky bit must also be rejected.
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o755)
	if _, err := findIn("framely-test-worker", []string{dir}, true); err == nil {
		t.Fatal("accepted worker inside world-writable parent directory")
	}
}
