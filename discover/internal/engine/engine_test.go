package engine

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/maartenpeels/mmm/discover/internal/config"
	"github.com/maartenpeels/mmm/discover/internal/jellyfin"
	"github.com/maartenpeels/mmm/discover/internal/pool"
	"github.com/maartenpeels/mmm/discover/internal/recommend"
	"github.com/maartenpeels/mmm/discover/internal/scryer"
	"github.com/maartenpeels/mmm/discover/internal/state"
	"github.com/maartenpeels/mmm/discover/internal/tmdb"
)

var now = time.Date(2026, 12, 18, 3, 0, 0, 0, time.UTC)

func days(n int) time.Duration { return time.Duration(n) * 24 * time.Hour }

// fakeScryer keeps titles in memory and records every change as a string.
type fakeScryer struct {
	titles  map[string]*scryer.Title
	added   []scryer.NewSeries
	changes []string
	nextID  int
	// busy is how many searches fail because another one is running.
	busy int
}

func (f *fakeScryer) QualityProfiles(context.Context) (map[string]string, error) {
	return map[string]string{"Discover": "qp-discover", "HD": "qp-hd"}, nil
}
func (f *fakeScryer) TagDefined(context.Context, string) (bool, error) { return true, nil }
func (f *fakeScryer) CreateTag(_ context.Context, label, _ string) error {
	f.changes = append(f.changes, "createTag "+label)
	return nil
}
func (f *fakeScryer) Titles(context.Context, string) ([]scryer.Title, error) {
	var out []scryer.Title
	for _, t := range f.titles {
		out = append(out, *t)
	}
	return out, nil
}
func (f *fakeScryer) Title(_ context.Context, id string) (*scryer.Title, error) {
	return f.titles[id], nil
}
func (f *fakeScryer) AddSeries(_ context.Context, s scryer.NewSeries) (scryer.Added, error) {
	f.nextID++
	id := fmt.Sprintf("new%d", f.nextID)
	f.added = append(f.added, s)
	f.changes = append(f.changes, "add "+s.Name)
	f.titles[id] = &scryer.Title{ID: id, Name: s.Name, Tags: s.Tags, Collections: []scryer.Collection{{
		CollectionType: "SEASON", CollectionIndex: "1", Episodes: []scryer.Episode{
			{ID: id + "e2", EpisodeType: "STANDARD", EpisodeNumber: "2"},
			{ID: id + "e1", EpisodeType: "STANDARD", EpisodeNumber: "1"},
			{ID: id + "e3", EpisodeType: "STANDARD", EpisodeNumber: "3"},
			{ID: id + "e4", EpisodeType: "STANDARD", EpisodeNumber: "4"},
		},
	}}}
	return scryer.Added{ID: id, Hydrated: true}, nil
}
func (f *fakeScryer) SetEpisodesMonitored(_ context.Context, ids []string, _ bool) error {
	f.changes = append(f.changes, "monitor "+strings.Join(ids, ","))
	return nil
}
func (f *fakeScryer) SetMonitoring(_ context.Context, id, mt, qp string) error {
	f.changes = append(f.changes, fmt.Sprintf("setMonitoring %s %s %s", id, mt, qp))
	return nil
}
func (f *fakeScryer) RemoveTag(_ context.Context, id, tag string) error {
	f.changes = append(f.changes, "removeTag "+id+" "+tag)
	return nil
}
func (f *fakeScryer) Search(_ context.Context, id string) error {
	if f.busy > 0 {
		f.busy--
		return scryer.ErrSearchBusy
	}
	f.changes = append(f.changes, "search "+id)
	return nil
}
func (f *fakeScryer) DeleteTitle(_ context.Context, id string) error {
	f.changes = append(f.changes, "delete "+id)
	delete(f.titles, id)
	return nil
}

type fakeMedia struct {
	series   []jellyfin.Item
	episodes []jellyfin.Item
	colID    string
	colItems []string
	changes  []string
}

func (f *fakeMedia) Users(context.Context) ([]jellyfin.User, error) {
	return []jellyfin.User{{ID: "u1", Name: "me"}}, nil
}
func (f *fakeMedia) Series(context.Context, string) ([]jellyfin.Item, error) { return f.series, nil }
func (f *fakeMedia) Episodes(context.Context, string) ([]jellyfin.Item, error) {
	return f.episodes, nil
}
func (f *fakeMedia) Collection(context.Context, string) (string, []string, error) {
	return f.colID, f.colItems, nil
}
func (f *fakeMedia) CreateCollection(_ context.Context, name string, ids []string) error {
	f.changes = append(f.changes, "create "+name+" "+strings.Join(ids, ","))
	return nil
}
func (f *fakeMedia) AddToCollection(_ context.Context, _ string, ids []string) error {
	f.changes = append(f.changes, "add "+strings.Join(ids, ","))
	return nil
}
func (f *fakeMedia) RemoveFromCollection(_ context.Context, _ string, ids []string) error {
	f.changes = append(f.changes, "remove "+strings.Join(ids, ","))
	return nil
}

// fakeMetadata recommends from a fixed graph; every show passes the filters.
type fakeMetadata struct {
	related map[int][]tmdb.Show
}

func (f *fakeMetadata) Related(_ context.Context, id int) ([]tmdb.Show, []tmdb.Show, error) {
	return f.related[id], nil, nil
}
func (f *fakeMetadata) Details(_ context.Context, id int) (tmdb.Details, error) {
	tvdb := id * 100
	d := tmdb.Details{
		ID: id, Name: fmt.Sprintf("Show %d", id), FirstAirDate: "2024-01-01", OriginalLanguage: "en",
		VoteAverage: 8, VoteCount: 1000, NumberOfEpisodes: 10,
		Seasons:          []tmdb.Season{{SeasonNumber: 1, EpisodeCount: 10}},
		LastEpisodeToAir: &tmdb.EpisodeRef{SeasonNumber: 1, EpisodeNumber: 10},
	}
	d.ExternalIDs.TVDBID = &tvdb
	return d, nil
}
func (f *fakeMetadata) FindByTVDB(context.Context, string) (int, error) { return 0, nil }

type fixture struct {
	t      *testing.T
	cfg    config.Config
	scryer *fakeScryer
	media  *fakeMedia
	meta   *fakeMetadata
}

// newFixture: the user finished "Seed" (TMDB 1) last week; TMDB recommends
// shows 2 and 3 for it.
func newFixture(t *testing.T) *fixture {
	lastWeek := now.Add(-days(7))
	one := 1
	f := &fixture{
		t: t,
		cfg: config.Config{
			StatePath: filepath.Join(t.TempDir(), "state.json"),
			Tag:       "discover", CollectionName: "Discover", QualityProfile: "Discover",
			BudgetBytes: 100 * config.GiB, AvgEpisodeBytes: config.GiB, MaxAddsPerRun: 1,
			Rules: pool.Rules{
				Scope: pool.Scope{Kind: pool.Episodes, Count: 3}, PromoteEpisodes: 2,
				RejectAfter: days(14), MinAge: days(28), Cooldown: days(90),
			},
			Seeds:  recommend.SeedOptions{HalfLife: days(180), SeasonRatio: 0.8, FavoriteBoost: 2},
			Filter: recommend.Filter{MinRating: 7},
		},
		scryer: &fakeScryer{titles: map[string]*scryer.Title{
			"seed": {ID: "seed", Name: "Seed", ExternalIDs: []scryer.ExternalID{{Source: "tmdb", Value: "1"}}},
		}},
		media: &fakeMedia{
			series: []jellyfin.Item{{ID: "js1", Name: "Seed", ProviderIDs: map[string]string{"Tmdb": "1"}}},
			episodes: []jellyfin.Item{
				{SeriesID: "js1", ParentIndexNumber: &one, UserData: jellyfin.UserData{Played: true, LastPlayedDate: &lastWeek}},
				{SeriesID: "js1", ParentIndexNumber: &one, UserData: jellyfin.UserData{Played: true, LastPlayedDate: &lastWeek}},
			},
		},
		meta: &fakeMetadata{related: map[int][]tmdb.Show{1: {{ID: 2, Name: "Show 2"}, {ID: 3, Name: "Show 3"}}}},
	}
	return f
}

func (f *fixture) run() *state.State {
	f.t.Helper()
	e := New(f.cfg, f.scryer, f.media, f.meta, slog.New(slog.NewTextHandler(io.Discard, nil)))
	e.Now = func() time.Time { return now }
	e.SearchRetry = time.Millisecond
	if err := e.Run(context.Background()); err != nil {
		f.t.Fatal(err)
	}
	st, err := state.Load(f.cfg.StatePath)
	if err != nil {
		f.t.Fatal(err)
	}
	return st
}

// inPool puts a show in the pool as if Discover had added it earlier.
func (f *fixture) inPool(tmdbID int, scryerID string, addedAgo time.Duration, tags ...string) {
	st, _ := state.Load(f.cfg.StatePath)
	e := &state.Entry{TMDBID: tmdbID, ScryerID: scryerID, Name: scryerID, AddedAt: now.Add(-addedAgo),
		SetupDone: true, EstimateBytes: 3 * config.GiB}
	e.Set(state.Pool, "", e.AddedAt)
	st.Entries[tmdbID] = e
	if err := st.Save(f.cfg.StatePath); err != nil {
		f.t.Fatal(err)
	}
	if tags == nil {
		tags = []string{"discover"}
	}
	f.scryer.titles[scryerID] = &scryer.Title{ID: scryerID, Name: scryerID, Tags: tags,
		ExternalIDs: []scryer.ExternalID{{Source: "tmdb", Value: fmt.Sprint(tmdbID)}}}
}

// watched records that the user played n episodes of a pool show at when.
func (f *fixture) watched(tmdbID, n int, when time.Time, favorite bool) {
	sid := fmt.Sprintf("js%d", tmdbID)
	f.media.series = append(f.media.series, jellyfin.Item{ID: sid, Name: sid,
		ProviderIDs: map[string]string{"Tmdb": fmt.Sprint(tmdbID)}, UserData: jellyfin.UserData{IsFavorite: favorite}})
	one := 1
	for i := 0; i < 10; i++ {
		ep := jellyfin.Item{SeriesID: sid, ParentIndexNumber: &one}
		if i < n {
			ep.UserData = jellyfin.UserData{Played: true, LastPlayedDate: &when}
		}
		f.media.episodes = append(f.media.episodes, ep)
	}
}

func TestDryRunChangesNothing(t *testing.T) {
	f := newFixture(t)
	f.cfg.DryRun = true
	f.inPool(50, "old", days(60))
	f.watched(50, 1, now.Add(-days(30)), false)

	st := f.run()
	if len(f.scryer.changes) > 0 || len(f.media.changes) > 0 {
		t.Fatalf("dry run changed things: %v %v", f.scryer.changes, f.media.changes)
	}
	if st.Entries[50].Status != state.Pool || len(st.Entries) != 1 {
		t.Fatalf("dry run changed state: %+v", st.Entries)
	}
}

func TestAddsTopRecommendationAndMonitorsFirstEpisodes(t *testing.T) {
	f := newFixture(t)
	st := f.run()

	if len(f.scryer.added) != 1 {
		t.Fatalf("added %d shows, want 1", len(f.scryer.added))
	}
	s := f.scryer.added[0]
	if s.TMDBID != 2 || s.TVDBID != "200" || s.MonitorType != scryer.MonitorNone || s.QualityProfileID != "qp-discover" || !slices.Equal(s.Tags, []string{"discover"}) {
		t.Errorf("added %+v", s)
	}
	want := []string{"add Show 2", "monitor new1e1,new1e2,new1e3", "search new1"}
	if !reflect.DeepEqual(f.scryer.changes, want) {
		t.Errorf("changes %v, want %v", f.scryer.changes, want)
	}
	e := st.Entries[2]
	if e == nil || e.Status != state.Pool || !e.SetupDone || e.EstimateBytes != 3*config.GiB || !slices.Equal(e.Because, []string{"Seed"}) {
		t.Errorf("state entry %+v", e)
	}
}

func TestSeasonScopeUsesAdvancedMonitoring(t *testing.T) {
	f := newFixture(t)
	f.cfg.Rules.Scope = pool.Scope{Kind: pool.Seasons, Count: 2}
	f.run()
	s := f.scryer.added[0]
	if s.MonitorType != scryer.MonitorAdvanced || !slices.Equal(s.Seasons, []int{1, 2}) {
		t.Errorf("added %+v", s)
	}
	if slices.ContainsFunc(f.scryer.changes, func(c string) bool { return strings.HasPrefix(c, "monitor ") }) {
		t.Errorf("season scope must not pick single episodes: %v", f.scryer.changes)
	}
}

func TestPromotesFavorite(t *testing.T) {
	f := newFixture(t)
	f.cfg.MaxAddsPerRun = 0
	f.cfg.PromoteQualityProfile = "HD"
	f.inPool(50, "liked", days(5))
	f.watched(50, 0, now, true)

	st := f.run()
	if st.Entries[50].Status != state.Promoted || st.Entries[50].Reason != "favorited" {
		t.Fatalf("entry %+v", st.Entries[50])
	}
	want := []string{"setMonitoring liked ALL_EPISODES qp-hd", "removeTag liked discover", "search liked"}
	if !reflect.DeepEqual(f.scryer.changes, want) {
		t.Errorf("changes %v, want %v", f.scryer.changes, want)
	}
}

func TestRejectsAbandonedShowAndDeletesFiles(t *testing.T) {
	f := newFixture(t)
	f.cfg.MaxAddsPerRun = 0
	f.inPool(50, "meh", days(40))
	f.watched(50, 1, now.Add(-days(20)), false)

	st := f.run()
	if st.Entries[50].Status != state.Rejected || !slices.Contains(f.scryer.changes, "delete meh") {
		t.Fatalf("entry %+v, changes %v", st.Entries[50], f.scryer.changes)
	}
}

func TestShowDeletedByHandIsRejectedWithoutDeleting(t *testing.T) {
	f := newFixture(t)
	f.cfg.MaxAddsPerRun = 0
	f.inPool(50, "gone", days(5))
	delete(f.scryer.titles, "gone")

	st := f.run()
	if st.Entries[50].Status != state.Rejected || len(f.scryer.changes) > 0 {
		t.Fatalf("entry %+v, changes %v", st.Entries[50], f.scryer.changes)
	}
}

func TestShowWithTagRemovedByHandIsKept(t *testing.T) {
	f := newFixture(t)
	f.cfg.MaxAddsPerRun = 0
	f.inPool(50, "kept", days(60), "favorites-of-mine")
	f.watched(50, 1, now.Add(-days(30)), false)

	st := f.run()
	if st.Entries[50].Status != state.Promoted || slices.Contains(f.scryer.changes, "delete kept") {
		t.Fatalf("entry %+v, changes %v", st.Entries[50], f.scryer.changes)
	}
}

func TestEvictsOldestUntouchedShowToMakeRoom(t *testing.T) {
	f := newFixture(t)
	f.cfg.BudgetBytes = 9 * config.GiB
	f.inPool(50, "older", days(60))
	f.inPool(51, "old", days(40))
	f.inPool(52, "young", days(3))

	st := f.run()
	if st.Entries[50].Status != state.Evicted || st.Entries[51].Status != state.Pool || st.Entries[2] == nil {
		t.Fatalf("entries: older %s, old %s, new %v", st.Entries[50].Status, st.Entries[51].Status, st.Entries[2])
	}
	if f.scryer.changes[0] != "delete older" {
		t.Errorf("eviction must happen before the add: %v", f.scryer.changes)
	}
}

func TestEmptyScryerAnswerAborts(t *testing.T) {
	f := newFixture(t)
	f.inPool(50, "show", days(5))
	f.scryer.titles = map[string]*scryer.Title{}

	e := New(f.cfg, f.scryer, f.media, f.meta, slog.New(slog.NewTextHandler(io.Discard, nil)))
	e.Now = func() time.Time { return now }
	if err := e.Run(context.Background()); err == nil {
		t.Fatal("want an error")
	}
	st, _ := state.Load(f.cfg.StatePath)
	if st.Entries[50].Status != state.Pool {
		t.Error("pool must be left alone")
	}
}

func TestCollectionSync(t *testing.T) {
	f := newFixture(t)
	f.cfg.MaxAddsPerRun = 0
	f.inPool(50, "a", days(5))
	f.inPool(51, "b", days(5))
	f.watched(50, 0, now, false)
	f.watched(51, 0, now, false)
	f.media.colID = "col"
	f.media.colItems = []string{"js50", "promoted-earlier"}

	f.run()
	want := []string{"add js51", "remove promoted-earlier"}
	if !reflect.DeepEqual(f.media.changes, want) {
		t.Errorf("collection changes %v, want %v", f.media.changes, want)
	}
}

func TestCollectionIsCreatedWhenMissing(t *testing.T) {
	f := newFixture(t)
	f.cfg.MaxAddsPerRun = 0
	f.inPool(50, "a", days(5))
	f.watched(50, 0, now, false)

	f.run()
	if want := []string{"create Discover js50"}; !reflect.DeepEqual(f.media.changes, want) {
		t.Errorf("collection changes %v, want %v", f.media.changes, want)
	}
}

func TestAdoptsTaggedShowMissingFromState(t *testing.T) {
	f := newFixture(t)
	f.cfg.MaxAddsPerRun = 0
	f.scryer.titles["orphan"] = &scryer.Title{ID: "orphan", Name: "Orphan", Tags: []string{"discover"},
		ExternalIDs: []scryer.ExternalID{{Source: "tmdb", Value: "60"}},
		Collections: []scryer.Collection{{CollectionType: "SEASON", CollectionIndex: "1", Episodes: []scryer.Episode{
			{ID: "o1", EpisodeType: "STANDARD", EpisodeNumber: "1"},
		}}}}

	st := f.run()
	e := st.Entries[60]
	if e == nil || e.Status != state.Pool || e.ScryerID != "orphan" || !e.SetupDone {
		t.Fatalf("entry %+v", e)
	}
	if !slices.Contains(f.scryer.changes, "monitor o1") || !slices.Contains(f.scryer.changes, "search orphan") {
		t.Fatalf("changes %v", f.scryer.changes)
	}
}

func TestUnwritableStateStopsBeforeChanges(t *testing.T) {
	f := newFixture(t)
	notADir := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notADir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f.cfg.StatePath = filepath.Join(notADir, "state.json")
	e := New(f.cfg, f.scryer, f.media, f.meta, slog.New(slog.DiscardHandler))
	e.Now = func() time.Time { return now }
	if err := e.Run(context.Background()); err == nil {
		t.Fatal("want an error")
	}
	if len(f.scryer.changes) > 0 {
		t.Fatalf("changed Scryer anyway: %v", f.scryer.changes)
	}
}

func TestSearchWaitsWhileAnotherRuns(t *testing.T) {
	f := newFixture(t)
	f.scryer.busy = 2
	st := f.run()

	e := st.Entries[2]
	if e == nil || !e.SetupDone || !slices.Contains(f.scryer.changes, "search new1") {
		t.Fatalf("entry %+v, changes %v", e, f.scryer.changes)
	}
}

func TestSearchGivesUpWhenStillBusy(t *testing.T) {
	f := newFixture(t)
	f.scryer.busy = searchAttempts
	st := f.run()

	if e := st.Entries[2]; e == nil || e.SetupDone {
		t.Fatalf("entry %+v", e)
	}
}
