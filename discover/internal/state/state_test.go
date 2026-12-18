package state

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadMissingFileIsEmpty(t *testing.T) {
	s, err := Load(filepath.Join(t.TempDir(), "nope.json"))
	if err != nil || len(s.Entries) != 0 {
		t.Fatalf("got %v, %v", s, err)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "state.json")
	at := time.Date(2026, 12, 18, 3, 0, 0, 0, time.UTC)
	s := New()
	s.Entries[7] = &Entry{TMDBID: 7, Name: "Seven", Status: Pool, AddedAt: at, Because: []string{"A"}}
	if err := s.Save(path); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	e := got.Entries[7]
	if e == nil || e.Name != "Seven" || !e.AddedAt.Equal(at) || e.Because[0] != "A" {
		t.Fatalf("round trip: %+v", e)
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Error("temp file left behind")
	}
}

func TestLoadCorruptFileFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	os.WriteFile(path, []byte("{"), 0o644)
	if _, err := Load(path); err == nil {
		t.Fatal("want an error for a corrupt file")
	}
}

func TestPoolOldestFirst(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s := New()
	s.Entries[1] = &Entry{TMDBID: 1, Status: Pool, AddedAt: base.Add(48 * time.Hour)}
	s.Entries[2] = &Entry{TMDBID: 2, Status: Rejected, AddedAt: base}
	s.Entries[3] = &Entry{TMDBID: 3, Status: Pool, AddedAt: base}
	p := s.Pool()
	if len(p) != 2 || p[0].TMDBID != 3 || p[1].TMDBID != 1 {
		t.Fatalf("pool order: %v, %v", p[0].TMDBID, p[len(p)-1].TMDBID)
	}
}
