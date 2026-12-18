package pool

import (
	"reflect"
	"testing"
	"time"

	"github.com/maartenpeels/mmm/discover/internal/state"
)

var now = time.Date(2026, 12, 18, 3, 0, 0, 0, time.UTC)

func days(n int) time.Duration { return time.Duration(n) * 24 * time.Hour }

func rules() Rules {
	return Rules{
		Scope:           Scope{Kind: Episodes, Count: 3},
		PromoteEpisodes: 2,
		RejectAfter:     days(14),
		MinAge:          days(28),
		Cooldown:        days(90),
	}
}

func TestParseScope(t *testing.T) {
	for in, want := range map[string]Scope{
		"episodes:3": {Episodes, 3},
		" Seasons:2": {Seasons, 2},
		"ALL":        {Kind: All},
	} {
		if got, err := ParseScope(in); err != nil || got != want {
			t.Errorf("ParseScope(%q) = %v, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "episodes", "episodes:0", "episodes:x", "movies:1"} {
		if _, err := ParseScope(bad); err == nil {
			t.Errorf("ParseScope(%q) should fail", bad)
		}
	}
}

func TestEpisodeCount(t *testing.T) {
	perSeason := func(s int) int { return map[int]int{1: 10, 2: 8}[s] }
	tests := []struct {
		scope Scope
		want  int
	}{
		{Scope{Episodes, 3}, 3},
		{Scope{Episodes, 50}, 10},
		{Scope{Seasons, 2}, 18},
		{Scope{Kind: All}, 25},
		{Scope{Seasons, 1}, 10},
	}
	for _, tt := range tests {
		if got := tt.scope.EpisodeCount(perSeason, 25); got != tt.want {
			t.Errorf("%s: got %d, want %d", tt.scope, got, tt.want)
		}
	}
	if got := (Scope{Seasons, 1}).EpisodeCount(func(int) int { return 0 }, 0); got != 1 {
		t.Errorf("unknown sizes should count as one episode, got %d", got)
	}
}

func TestClassify(t *testing.T) {
	r := rules()
	in := Signals{InScryer: true, Tagged: true}
	with := func(f func(*Signals)) Signals { s := in; f(&s); return s }
	tests := []struct {
		name string
		sig  Signals
		want state.Status
	}{
		{"untouched", in, state.Pool},
		{"deleted by hand", Signals{}, state.Rejected},
		{"tag removed by hand", with(func(s *Signals) { s.Tagged = false }), state.Promoted},
		{"favorite", with(func(s *Signals) { s.Favorite = true }), state.Promoted},
		{"favorite beats stopped watching", with(func(s *Signals) { s.Favorite = true; s.Played = 1; s.LastPlayed = now.Add(-days(30)) }), state.Promoted},
		{"watched two", with(func(s *Signals) { s.Played = 2; s.LastPlayed = now }), state.Promoted},
		{"watched one recently", with(func(s *Signals) { s.Played = 1; s.LastPlayed = now.Add(-days(3)) }), state.Pool},
		{"watched one long ago", with(func(s *Signals) { s.Played = 1; s.LastPlayed = now.Add(-days(15)) }), state.Rejected},
	}
	for _, tt := range tests {
		if got, _ := r.Classify(tt.sig, now); got != tt.want {
			t.Errorf("%s: got %s, want %s", tt.name, got, tt.want)
		}
	}

	r.Scope = Scope{Episodes, 1}
	if got, _ := r.Classify(with(func(s *Signals) { s.Played = 1; s.LastPlayed = now.Add(-days(30)) }), now); got != state.Promoted {
		t.Errorf("with a one-episode scope, watching it promotes; got %s", got)
	}
}

func TestEvictable(t *testing.T) {
	r := rules()
	old := state.Entry{AddedAt: now.Add(-days(30))}
	young := state.Entry{AddedAt: now.Add(-days(10))}
	if !r.Evictable(old, Signals{}, now) {
		t.Error("old untouched show should be evictable")
	}
	if r.Evictable(young, Signals{}, now) {
		t.Error("young show must not be evicted")
	}
	if r.Evictable(old, Signals{Played: 1}, now) || r.Evictable(old, Signals{Favorite: true}, now) {
		t.Error("watched or favorited shows must not be evicted")
	}
}

func TestEligible(t *testing.T) {
	r := rules()
	st := state.New()
	st.Entries[1] = &state.Entry{Status: state.Rejected, StatusAt: now.Add(-days(400))}
	st.Entries[2] = &state.Entry{Status: state.Evicted, StatusAt: now.Add(-days(30))}
	st.Entries[3] = &state.Entry{Status: state.Evicted, StatusAt: now.Add(-days(91))}
	st.Entries[4] = &state.Entry{Status: state.Pool}
	st.Entries[5] = &state.Entry{Status: state.Promoted}
	inLib := map[int]bool{6: true}
	want := map[int]bool{1: false, 2: false, 3: true, 4: false, 5: false, 6: false, 7: true}
	for id, w := range want {
		if got := r.Eligible(id, st, inLib, now); got != w {
			t.Errorf("Eligible(%d) = %v, want %v", id, got, w)
		}
	}
}

func TestUsedBytes(t *testing.T) {
	e := state.Entry{SetupDone: true, EstimateBytes: 100}
	tests := []struct {
		name  string
		entry state.Entry
		usage Usage
		want  int64
	}{
		{"downloading counts the estimate", e, Usage{30, 1, 3}, 100},
		{"complete counts the real size", e, Usage{60, 3, 3}, 60},
		{"bigger than estimated counts the real size", e, Usage{150, 1, 3}, 150},
		{"setup pending counts the estimate", state.Entry{EstimateBytes: 100}, Usage{60, 3, 3}, 100},
	}
	for _, tt := range tests {
		if got := UsedBytes(tt.entry, tt.usage); got != tt.want {
			t.Errorf("%s: got %d, want %d", tt.name, got, tt.want)
		}
	}
}

func TestPlanFill(t *testing.T) {
	old, older := now.Add(-days(60)), now.Add(-days(90))
	tests := []struct {
		name       string
		cands      []Item
		used       int64
		evictable  []Resident
		maxAdds    int
		wantAdds   []int
		wantEvicts []int
	}{
		{"fits", []Item{{1, 30}, {2, 30}}, 0, nil, 5, []int{1, 2}, nil},
		{"respects max adds", []Item{{1, 10}, {2, 10}}, 0, nil, 1, []int{1}, nil},
		{"skips one too big, takes a smaller one", []Item{{1, 80}, {2, 20}}, 50, nil, 5, []int{2}, nil},
		{"never bigger than the whole budget", []Item{{1, 150}}, 0, []Resident{{Item{9, 90}, old}}, 5, nil, nil},
		{"evicts oldest first, only as needed", []Item{{1, 40}}, 90,
			[]Resident{{Item{8, 30}, old}, {Item{9, 30}, older}}, 5, []int{1}, []int{9}},
		{"no pointless eviction", []Item{{1, 60}}, 90, []Resident{{Item{9, 20}, old}}, 5, nil, nil},
		{"each show evicted once", []Item{{1, 30}, {2, 30}}, 100,
			[]Resident{{Item{8, 30}, old}, {Item{9, 30}, older}}, 5, []int{1, 2}, []int{9, 8}},
	}
	for _, tt := range tests {
		adds, evicts := PlanFill(tt.cands, tt.used, 100, tt.evictable, tt.maxAdds)
		if !reflect.DeepEqual(adds, tt.wantAdds) || !reflect.DeepEqual(evicts, tt.wantEvicts) {
			t.Errorf("%s: adds %v evicts %v, want %v %v", tt.name, adds, evicts, tt.wantAdds, tt.wantEvicts)
		}
	}
}
