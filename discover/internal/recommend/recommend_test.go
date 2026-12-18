package recommend

import (
	"math"
	"reflect"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 18, 3, 0, 0, 0, time.UTC)

func days(n int) time.Duration { return time.Duration(n) * 24 * time.Hour }

var opts = SeedOptions{HalfLife: days(180), SeasonRatio: 0.8, FavoriteBoost: 2}

func season(total, played int, ago time.Duration) map[int]*SeasonView {
	return map[int]*SeasonView{1: {Total: total, Played: played, LastPlayed: now.Add(-ago)}}
}

func TestWeight(t *testing.T) {
	tests := []struct {
		name string
		s    SeriesView
		want float64
	}{
		{"finished just now", SeriesView{Seasons: season(10, 10, 0)}, 1},
		{"finished one half-life ago", SeriesView{Seasons: season(10, 10, days(180))}, 0.5},
		{"mostly watched counts", SeriesView{Seasons: season(10, 8, 0)}, 1},
		{"barely started", SeriesView{Seasons: season(10, 2, 0)}, 0},
		{"specials don't count", SeriesView{Seasons: map[int]*SeasonView{0: {Total: 2, Played: 2, LastPlayed: now}}}, 0},
		{"favorite never watched", SeriesView{Favorite: true}, 2},
		{"old favorite counts fully", SeriesView{Favorite: true, Seasons: season(10, 10, days(720))}, 2},
		{"most recent season wins", SeriesView{Seasons: map[int]*SeasonView{
			1: {Total: 5, Played: 5, LastPlayed: now.Add(-days(360))},
			2: {Total: 5, Played: 5, LastPlayed: now},
		}}, 1},
	}
	for _, tt := range tests {
		if got := opts.Weight(tt.s, now); math.Abs(got-tt.want) > 1e-9 {
			t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestSeedsMergesUsersAndSkips(t *testing.T) {
	alice := map[int]*SeriesView{
		1: {TMDBID: 1, Name: "One", Seasons: season(10, 10, days(180))},
		2: {TMDBID: 2, Name: "Two", Seasons: season(10, 10, 0)},
	}
	bob := map[int]*SeriesView{
		1: {TMDBID: 1, Name: "One", Seasons: season(10, 10, 0)},
		3: {TMDBID: 3, Name: "Three", Seasons: season(10, 1, 0)},
	}
	got := opts.Seeds([]map[int]*SeriesView{alice, bob}, now, func(id int) bool { return id == 2 })
	want := []Seed{{TMDBID: 1, Name: "One", Weight: 1}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestRank(t *testing.T) {
	seeds := []Seed{{TMDBID: 1, Name: "Alpha", Weight: 1}, {TMDBID: 2, Name: "Beta", Weight: 0.5}}
	related := map[int]Related{
		1: {Recommendations: []Show{{10, "Ten"}}, Similar: []Show{{11, "Eleven"}}},
		2: {Recommendations: []Show{{10, "Ten"}, {12, "Twelve"}}},
	}
	got := Rank(seeds, related)
	var ids []int
	for _, c := range got {
		ids = append(ids, c.TMDBID)
	}
	if want := []int{10, 11, 12}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("order = %v, want %v", ids, want)
	}
	if got[0].Score != 1.5 || !reflect.DeepEqual(got[0].Because, []string{"Alpha", "Beta"}) {
		t.Errorf("top = %+v", got[0])
	}
}

func TestFilterReject(t *testing.T) {
	f := Filter{MinRating: 7, MinVotes: 200, Languages: []string{"en", "nl"}, ExcludeGenres: []string{"Reality"}, RequireFinishedSeason: true}
	good := Info{Rating: 8, Votes: 1000, Language: "en", Season1Episodes: 10, LastAiredSeason: 2, LastAiredEpisode: 3}
	with := func(mod func(*Info)) Info { i := good; mod(&i); return i }
	tests := []struct {
		name string
		info Info
		want string
	}{
		{"passes", good, ""},
		{"low rating", with(func(i *Info) { i.Rating = 6.5 }), "rating too low"},
		{"few votes", with(func(i *Info) { i.Votes = 10 }), "too few votes"},
		{"language", with(func(i *Info) { i.Language = "ko" }), "language ko"},
		{"genre, any case", with(func(i *Info) { i.Genres = []string{"Drama", "reality"} }), "genre reality"},
		{"season 1 airing", with(func(i *Info) { i.LastAiredSeason, i.LastAiredEpisode = 1, 4 }), "no finished season yet"},
		{"season 1 done", with(func(i *Info) { i.LastAiredSeason, i.LastAiredEpisode = 1, 10 }), ""},
		{"nothing aired", with(func(i *Info) { i.LastAiredSeason = 0 }), "no finished season yet"},
	}
	for _, tt := range tests {
		if got := f.Reject(tt.info); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
	if got := (Filter{}).Reject(Info{Language: "ko"}); got != "" {
		t.Errorf("an empty filter rejects nothing, got %q", got)
	}
}
