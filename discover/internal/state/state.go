// Package state remembers every show Discover has added and what became of
// it, so rejected shows never come back and evicted ones wait out a cooldown.
package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

type Status string

const (
	Pool     Status = "pool"
	Promoted Status = "promoted"
	Rejected Status = "rejected"
	Evicted  Status = "evicted"
)

// Entry is one show Discover added, keyed by TMDB id.
type Entry struct {
	TMDBID        int       `json:"tmdbId"`
	ScryerID      string    `json:"scryerId"`
	Name          string    `json:"name"`
	Status        Status    `json:"status"`
	AddedAt       time.Time `json:"addedAt"`
	StatusAt      time.Time `json:"statusAt"`
	SetupDone     bool      `json:"setupDone"`
	EstimateBytes int64     `json:"estimateBytes"`
	Score         float64   `json:"score"`
	Because       []string  `json:"because,omitempty"`
	Reason        string    `json:"reason,omitempty"`
}

func (e *Entry) Set(s Status, reason string, at time.Time) {
	e.Status, e.Reason, e.StatusAt = s, reason, at
}

type State struct {
	Entries map[int]*Entry `json:"entries"`
}

func New() *State { return &State{Entries: map[int]*Entry{}} }

// Load reads the state file; a missing file is an empty state.
func Load(path string) (*State, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return New(), nil
	}
	if err != nil {
		return nil, fmt.Errorf("read state: %w", err)
	}
	s := New()
	if err := json.Unmarshal(data, s); err != nil {
		return nil, fmt.Errorf("parse state %s: %w", path, err)
	}
	if s.Entries == nil {
		s.Entries = map[int]*Entry{}
	}
	return s, nil
}

// Save writes the state atomically.
func (s *State) Save(path string) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("save state: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("save state: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("save state: %w", err)
	}
	return nil
}

// Pool returns the shows currently on trial, oldest first.
func (s *State) Pool() []*Entry {
	var out []*Entry
	for _, e := range s.Entries {
		if e.Status == Pool {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].AddedAt.Equal(out[j].AddedAt) {
			return out[i].AddedAt.Before(out[j].AddedAt)
		}
		return out[i].TMDBID < out[j].TMDBID
	})
	return out
}
