package agent

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// Item 20 (loose end): a running core's log used to be rotated only in
// startLocked, so a core that never restarted could grow its log past
// the 8MB threshold without bound. The watchdog now copy-truncates in
// place; with one backup kept, each core's logs cap at ~2x the
// rotation size (16MB at the default 8MB).

func setLogRotateBytes(t *testing.T, n int64) {
	t.Helper()
	old := coreLogRotateBytes
	coreLogRotateBytes = n
	t.Cleanup(func() { coreLogRotateBytes = old })
}

func fileSize(t *testing.T, path string) int64 {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	return st.Size()
}

func TestRotateLogInPlaceCapsLog(t *testing.T) {
	setLogRotateBytes(t, 1024)
	dir := t.TempDir()
	path := filepath.Join(dir, "xray.log")

	// Below the cap: untouched, no backup created.
	if err := os.WriteFile(path, bytes.Repeat([]byte("a"), 100), 0o640); err != nil {
		t.Fatal(err)
	}
	rotateLogInPlace(path)
	if got := fileSize(t, path); got != 100 {
		t.Fatalf("small log size = %d, want 100 (untouched)", got)
	}
	if _, err := os.Stat(path + ".1"); !os.IsNotExist(err) {
		t.Fatalf("small log should have no backup, stat err = %v", err)
	}

	// Over the cap: content moves to .1, live file restarts empty —
	// the running core keeps appending to the same inode.
	big := bytes.Repeat([]byte("b"), 3000)
	if err := os.WriteFile(path, big, 0o640); err != nil {
		t.Fatal(err)
	}
	rotateLogInPlace(path)
	if got := fileSize(t, path); got != 0 {
		t.Fatalf("rotated log size = %d, want 0", got)
	}
	if got := fileSize(t, path+".1"); got != 3000 {
		t.Fatalf("backup size = %d, want 3000", got)
	}
	got, err := os.ReadFile(path + ".1")
	if err != nil || !bytes.Equal(got, big) {
		t.Fatalf("backup content mismatch (err %v)", err)
	}

	// A second rotation replaces the backup: total stays capped at
	// ~2x the rotation size instead of growing a .2, .3, ...
	if err := os.WriteFile(path, bytes.Repeat([]byte("c"), 2500), 0o640); err != nil {
		t.Fatal(err)
	}
	rotateLogInPlace(path)
	if got := fileSize(t, path+".1"); got != 2500 {
		t.Fatalf("second backup size = %d, want 2500 (replaced)", got)
	}
	if _, err := os.Stat(path + ".2"); !os.IsNotExist(err) {
		t.Fatalf("no .2 backup should exist, stat err = %v", err)
	}
}

// rotateCoreLogs applies the in-place rotation to every known core
// log in the agent dir (and tolerates missing ones, e.g. mita).
func TestRotateCoreLogs(t *testing.T) {
	setLogRotateBytes(t, 1024)
	dir := t.TempDir()
	for _, name := range []string{"xray", "singbox"} {
		if err := os.WriteFile(filepath.Join(dir, name+".log"), bytes.Repeat([]byte("x"), 2000), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	c := &Cores{dir: dir}
	c.rotateCoreLogs()
	for _, name := range []string{"xray", "singbox"} {
		if got := fileSize(t, filepath.Join(dir, name+".log")); got != 0 {
			t.Fatalf("%s.log size = %d, want 0 after watchdog rotation", name, got)
		}
		if got := fileSize(t, filepath.Join(dir, name+".log.1")); got != 2000 {
			t.Fatalf("%s.log.1 size = %d, want 2000", name, got)
		}
	}
}
