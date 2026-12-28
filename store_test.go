package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/matchmaterial-theoretical-vs-actual/internal/recon"
)

// Trap 23: a damaged file never opens as an empty book.
func TestDamagedDataFilesAreRefused(t *testing.T) {
	for name, content := range map[string]string{
		"empty":        "",
		"cut off":      `{"project":{"name":"x"},"entries":[{"seq":1,`,
		"not json":     "hello",
		"resequenced":  `{"elements":[],"entries":[{"seq":2,"kind":"receipt","material":"cement","qty":1000,"date":"2026-12-01","ref":"a"}]}`,
		"lost element": `{"elements":[],"entries":[{"seq":1,"kind":"issue","element":"E9","material":"cement","qty":1000,"date":"2026-12-01"}]}`,
	} {
		path := filepath.Join(t.TempDir(), "book.json")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenStore(path); err == nil {
			t.Errorf("%s data file opened", name)
		}
	}
}

func TestSavedBookReopens(t *testing.T) {
	path := filepath.Join(t.TempDir(), "book.json")
	s, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Write(func(b *recon.Book) error {
		_, err := b.Append(recon.Entry{Kind: recon.KindReceipt, Material: "cement", Qty: 5000, Date: "2026-12-01", Ref: "CH-9"}, time.Now())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	again, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	again.Read(func(b *recon.Book) {
		if len(b.Entries) != 1 || b.Entries[0].Ref != "CH-9" {
			t.Fatalf("reopened %+v", b.Entries)
		}
	})
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0o600 {
		t.Errorf("data file mode %v", info.Mode().Perm())
	}
}

func TestFailedWriteChangesNothing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	s, err := OpenStore(filepath.Join(dir, "book.json"))
	if err != nil {
		t.Fatal(err)
	}
	name := func() (n string) { s.Read(func(b *recon.Book) { n = b.Project.Name }); return }
	rename := func(to string, fail error) error {
		return s.Write(func(b *recon.Book) error { b.Project.Name = to; return fail })
	}
	if err := rename("Good", nil); err != nil {
		t.Fatal(err)
	}
	if err := rename("Rejected", errors.New("no")); err == nil || name() != "Good" {
		t.Fatalf("a rejected edit left %q in memory", name())
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, nil, 0o600); err != nil { // the folder is now a file, so every save fails
		t.Fatal(err)
	}
	if err := rename("Unsaved", nil); err == nil || !strings.Contains(err.Error(), "") || name() != "Good" {
		t.Fatalf("a failed save left %q in memory", name())
	}
}
