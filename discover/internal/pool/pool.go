// Package pool holds the rules for the size-capped set of shows on trial:
// what gets promoted, rejected or evicted, and what fits in the budget.
package pool

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/maartenpeels/mmm/discover/internal/state"
)

type ScopeKind string

const (
	Episodes ScopeKind = "episodes"
	Seasons  ScopeKind = "seasons"
	All      ScopeKind = "all"
)

// Scope is how much of a new show gets downloaded: the first Count episodes
// of season 1, the first Count seasons, or everything.
type Scope struct {
	Kind  ScopeKind
	Count int
}

func (s Scope) String() string {
	if s.Kind == All {
		return string(All)
	}
	return fmt.Sprintf("%s:%d", s.Kind, s.Count)
}

func ParseScope(v string) (Scope, error) {
	v = strings.ToLower(strings.TrimSpace(v))
	if v == string(All) {
		return Scope{Kind: All}, nil
	}
	kind, count, ok := strings.Cut(v, ":")
	n, err := strconv.Atoi(count)
	if ok && err == nil && n >= 1 && (ScopeKind(kind) == Episodes || ScopeKind(kind) == Seasons) {
		return Scope{Kind: ScopeKind(kind), Count: n}, nil
	}
	return Scope{}, fmt.Errorf("scope %q: want episodes:N, seasons:N or all", v)
}

// EpisodeCount is how many episodes the scope covers, given episodes per
// season and the show's total.
func (s Scope) EpisodeCount(seasonEpisodes func(season int) int, total int) int {
	var n int
	switch s.Kind {
	case Episodes:
		n = s.Count
		if season1 := seasonEpisodes(1); season1 > 0 && season1 < n {
			n = season1
		}
	case Seasons:
		for i := 1; i <= s.Count; i++ {
			n += seasonEpisodes(i)
		}
	case All:
		n = total
	}
	return max(n, 1)
}

type Rules struct {
	Scope           Scope
	PromoteEpisodes int
	RejectAfter     time.Duration
	MinAge          time.Duration
	Cooldown        time.Duration
}

// promoteThreshold never asks for more episodes than the scope downloads.
func (r Rules) promoteThreshold() int {
	t := r.PromoteEpisodes
	if r.Scope.Kind == Episodes && r.Scope.Count < t {
		t = r.Scope.Count
	}
	return max(t, 1)
}

// Signals is what the media server says about a pool show, over all users.
type Signals struct {
	InScryer   bool
	Tagged     bool
	Played     int
	Favorite   bool
	LastPlayed time.Time
}

// Classify decides what happens to a pool show; state.Pool means "keep".
func (r Rules) Classify(sig Signals, now time.Time) (state.Status, string) {
	switch {
	case !sig.InScryer:
		return state.Rejected, "deleted by hand"
	case !sig.Tagged:
		return state.Promoted, "tag removed by hand"
	case sig.Favorite:
		return state.Promoted, "favorited"
	case sig.Played >= r.promoteThreshold():
		return state.Promoted, "watched enough"
	case sig.Played > 0 && now.Sub(sig.LastPlayed) >= r.RejectAfter:
		return state.Rejected, "stopped watching"
	}
	return state.Pool, ""
}

// Evictable reports whether an untouched pool show may make room.
func (r Rules) Evictable(e state.Entry, sig Signals, now time.Time) bool {
	return sig.Played == 0 && !sig.Favorite && now.Sub(e.AddedAt) >= r.MinAge
}

// Eligible reports whether a show may be added: not in the library, never
// added before, or evicted longer ago than the cooldown.
func (r Rules) Eligible(tmdbID int, st *state.State, inLibrary map[int]bool, now time.Time) bool {
	if inLibrary[tmdbID] {
		return false
	}
	e := st.Entries[tmdbID]
	return e == nil || (e.Status == state.Evicted && now.Sub(e.StatusAt) >= r.Cooldown)
}

// Usage is what Scryer reports about a pool show's files.
type Usage struct {
	SizeBytes         int64
	EpisodesOwned     int
	EpisodesMonitored int
}

// UsedBytes is what a pool show counts against the budget: its real size
// once everything wanted is on disk, the estimate while it is still coming.
func UsedBytes(e state.Entry, u Usage) int64 {
	done := e.SetupDone && u.EpisodesMonitored > 0 && u.EpisodesOwned >= u.EpisodesMonitored
	if done || u.SizeBytes > e.EstimateBytes {
		return u.SizeBytes
	}
	return e.EstimateBytes
}

type Item struct {
	TMDBID int
	Bytes  int64
}

type Resident struct {
	Item
	AddedAt time.Time
}

// PlanFill picks candidates to add (best first) and untouched shows to evict
// (oldest first) to make room within budget. It only evicts when that makes
// the next candidate fit.
func PlanFill(candidates []Item, used, budget int64, evictable []Resident, maxAdds int) (adds, evicts []int) {
	ev := append([]Resident(nil), evictable...)
	sort.SliceStable(ev, func(i, j int) bool { return ev[i].AddedAt.Before(ev[j].AddedAt) })
	for _, c := range candidates {
		if len(adds) >= maxAdds {
			break
		}
		if c.Bytes > budget {
			continue
		}
		if c.Bytes > budget-used {
			var reclaimable int64
			for _, e := range ev {
				reclaimable += e.Bytes
			}
			if budget-used+reclaimable < c.Bytes {
				continue
			}
			for c.Bytes > budget-used {
				used -= ev[0].Bytes
				evicts = append(evicts, ev[0].TMDBID)
				ev = ev[1:]
			}
		}
		adds = append(adds, c.TMDBID)
		used += c.Bytes
	}
	return adds, evicts
}
