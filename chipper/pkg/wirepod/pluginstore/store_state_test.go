package pluginstore

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeStateFile(t *testing.T, dir string, raw []byte) string {
	t.Helper()
	p := filepath.Join(dir, stateFile)
	if err := os.WriteFile(p, raw, 0600); err != nil {
		t.Fatal(err)
	}
	return p
}

func corruptBackups(t *testing.T, dir string) []string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(dir, stateFile+".corrupt*"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestOpenStoreUnsupportedStateLeftUntouched(t *testing.T) {
	cases := []struct{ name, raw string }{
		{"future version", `{"schema":"wirepod_plugin_store_state","version":2,"installed":{},"v2Only":true}`},
		{"future version incompatible types", `{"schema":"wirepod_plugin_store_state","version":2,"installed":["x"]}`},
		{"foreign schema", `{"schema":"something_else","version":1,"installed":{}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			p := writeStateFile(t, dir, []byte(tc.raw))
			s, err := OpenStore(dir)
			if err != nil {
				t.Fatalf("OpenStore: %v", err)
			}
			if !strings.Contains(s.LoadError(), "unsupported") {
				t.Fatalf("LoadError = %q, want unsupported warning", s.LoadError())
			}
			if err := s.Save(); !errors.Is(err, ErrStoreReadOnly) {
				t.Fatalf("Save: want ErrStoreReadOnly, got %v", err)
			}
			if err := s.SaveBundle("demo", []byte("x")); !errors.Is(err, ErrStoreReadOnly) {
				t.Fatalf("SaveBundle: want ErrStoreReadOnly, got %v", err)
			}
			if err := s.DeleteBundle("demo"); !errors.Is(err, ErrStoreReadOnly) {
				t.Fatalf("DeleteBundle: want ErrStoreReadOnly, got %v", err)
			}
			if got, err := os.ReadFile(p); err != nil || !bytes.Equal(got, []byte(tc.raw)) {
				t.Fatalf("state file modified: %q (err %v)", got, err)
			}
			if b := corruptBackups(t, dir); len(b) != 0 {
				t.Fatalf("unsupported state quarantined as corrupt: %v", b)
			}
		})
	}
}

func TestOpenStoreCorruptBackupRotation(t *testing.T) {
	dir := t.TempDir()
	first := []byte(`{"schema":`)
	second := []byte(`not json at all`)

	writeStateFile(t, dir, first)
	s, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s.LoadError(), stateFile+".corrupt") {
		t.Fatalf("LoadError = %q, want backup name", s.LoadError())
	}
	if err := s.Save(); err != nil {
		t.Fatalf("Save after backup must work: %v", err)
	}

	writeStateFile(t, dir, first)
	if _, err := OpenStore(dir); err != nil {
		t.Fatal(err)
	}
	if n := len(corruptBackups(t, dir)); n != 1 {
		t.Fatalf("identical corruption duplicated: %d backups", n)
	}

	writeStateFile(t, dir, second)
	if _, err := OpenStore(dir); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, stateFile+".corrupt")); err != nil || !bytes.Equal(got, first) {
		t.Fatalf("first backup lost or modified: %q (err %v)", got, err)
	}
	rotated, err := filepath.Glob(filepath.Join(dir, stateFile+".corrupt.*"))
	if err != nil || len(rotated) != 1 {
		t.Fatalf("want one rotated backup, got %v (err %v)", rotated, err)
	}
	if got, err := os.ReadFile(rotated[0]); err != nil || !bytes.Equal(got, second) {
		t.Fatalf("rotated backup content = %q (err %v), want %q", got, err, second)
	}
}
