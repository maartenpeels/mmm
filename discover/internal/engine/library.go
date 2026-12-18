package engine

import (
	"errors"
	"strconv"
	"strings"

	"github.com/maartenpeels/mmm/discover/internal/jellyfin"
	"github.com/maartenpeels/mmm/discover/internal/pool"
	"github.com/maartenpeels/mmm/discover/internal/recommend"
	"github.com/maartenpeels/mmm/discover/internal/scryer"
	"github.com/maartenpeels/mmm/discover/internal/state"
)

// watchHistory is the media server's side of the library, keyed by TMDB id.
type watchHistory struct {
	// perUser holds each selected user's view of every series.
	perUser []map[int]*recommend.SeriesView
	// signals merges all users: most episodes played, any favorite, latest play.
	signals map[int]pool.Signals
	// seriesID is the media server's id for each series.
	seriesID map[int]string
}

func (r *run) loadLibrary() error {
	titles, err := r.scryer.Titles(r.ctx, "")
	if err != nil {
		return err
	}
	// With no titles every pool show would look deleted by hand and be
	// rejected for good, so an empty answer is treated as an error.
	if len(titles) == 0 && len(r.state.Pool()) > 0 {
		return errors.New("scryer returned no titles while the pool is not empty")
	}
	r.titles = make(map[string]scryer.Title, len(titles))
	r.inLibrary = map[int]bool{}
	for _, t := range titles {
		r.titles[t.ID] = t
		if id := t.TMDBID(); id > 0 {
			r.inLibrary[id] = true
		}
	}
	r.adoptUntracked(titles)
	return nil
}

// adoptUntracked takes tagged titles the state doesn't know into the pool,
// such as shows added by a run that couldn't save its state.
func (r *run) adoptUntracked(titles []scryer.Title) {
	known := map[string]bool{}
	for _, e := range r.state.Entries {
		known[e.ScryerID] = true
	}
	for _, t := range titles {
		id := t.TMDBID()
		if !t.HasTag(r.cfg.Tag) || known[t.ID] || id <= 0 || r.state.Entries[id] != nil {
			continue
		}
		eps := r.cfg.Rules.Scope.EpisodeCount(func(n int) int { return len(t.SeasonEpisodes(n)) }, len(t.EpisodeIDs()))
		e := &state.Entry{TMDBID: id, ScryerID: t.ID, Name: t.Name, AddedAt: r.now,
			EstimateBytes: int64(eps) * r.cfg.AvgEpisodeBytes, Because: []string{"adopted"}}
		e.Set(state.Pool, "tagged in Scryer but not in the state", r.now)
		r.state.Entries[id] = e
		r.log.Info("adopt untracked show", "show", t.Name)
	}
}

func (r *run) loadWatchHistory() error {
	users, err := r.media.Users(r.ctx)
	if err != nil {
		return err
	}
	r.history = watchHistory{signals: map[int]pool.Signals{}, seriesID: map[int]string{}}
	tvdbCache := map[string]int{}
	for _, u := range users {
		if !r.selectedUser(u) {
			continue
		}
		views, err := r.userViews(u.ID, tvdbCache)
		if err != nil {
			return err
		}
		r.history.perUser = append(r.history.perUser, views)
		for id, v := range views {
			r.history.signals[id] = mergeSignals(r.history.signals[id], v)
		}
	}
	return nil
}

func (r *run) selectedUser(u jellyfin.User) bool {
	if len(r.cfg.Users) == 0 {
		return true
	}
	for _, want := range r.cfg.Users {
		if strings.EqualFold(want, u.Name) || want == u.ID {
			return true
		}
	}
	return false
}

func (r *run) userViews(userID string, tvdbCache map[string]int) (map[int]*recommend.SeriesView, error) {
	series, err := r.media.Series(r.ctx, userID)
	if err != nil {
		return nil, err
	}
	episodes, err := r.media.Episodes(r.ctx, userID)
	if err != nil {
		return nil, err
	}
	views := map[int]*recommend.SeriesView{}
	bySeriesID := map[string]*recommend.SeriesView{}
	for _, s := range series {
		id := r.tmdbID(s, tvdbCache)
		if id == 0 {
			continue
		}
		r.history.seriesID[id] = s.ID
		r.inLibrary[id] = true
		v := &recommend.SeriesView{TMDBID: id, Name: s.Name, Favorite: s.UserData.IsFavorite, Seasons: map[int]*recommend.SeasonView{}}
		views[id] = v
		bySeriesID[s.ID] = v
	}
	for _, ep := range episodes {
		v := bySeriesID[ep.SeriesID]
		if v == nil || ep.ParentIndexNumber == nil {
			continue
		}
		sv := v.Seasons[*ep.ParentIndexNumber]
		if sv == nil {
			sv = &recommend.SeasonView{}
			v.Seasons[*ep.ParentIndexNumber] = sv
		}
		sv.Total++
		if ep.UserData.Played {
			sv.Played++
			if lp := ep.UserData.LastPlayedDate; lp != nil && lp.After(sv.LastPlayed) {
				sv.LastPlayed = *lp
			}
		}
	}
	return views, nil
}

// tmdbID gets a series' TMDB id, falling back to a TVDB lookup.
func (r *run) tmdbID(s jellyfin.Item, tvdbCache map[string]int) int {
	if id, _ := strconv.Atoi(s.ProviderID("Tmdb")); id > 0 {
		return id
	}
	tvdb := s.ProviderID("Tvdb")
	if tvdb == "" {
		return 0
	}
	if id, ok := tvdbCache[tvdb]; ok {
		return id
	}
	id, err := r.metadata.FindByTVDB(r.ctx, tvdb)
	if err != nil {
		r.log.Warn("tvdb lookup failed", "series", s.Name, "err", err)
	}
	tvdbCache[tvdb] = id
	return id
}

func mergeSignals(sig pool.Signals, v *recommend.SeriesView) pool.Signals {
	played := 0
	for _, sv := range v.Seasons {
		played += sv.Played
		if sv.LastPlayed.After(sig.LastPlayed) {
			sig.LastPlayed = sv.LastPlayed
		}
	}
	sig.Played = max(sig.Played, played)
	sig.Favorite = sig.Favorite || v.Favorite
	return sig
}

// signals combines watch history with what Scryer knows about a pool show.
func (r *run) signals(e *state.Entry) pool.Signals {
	sig := r.history.signals[e.TMDBID]
	t, ok := r.titles[e.ScryerID]
	sig.InScryer = ok
	sig.Tagged = ok && t.HasTag(r.cfg.Tag)
	return sig
}

func (r *run) usage(e *state.Entry) (pool.Usage, bool) {
	t, ok := r.titles[e.ScryerID]
	if !ok {
		return pool.Usage{}, false
	}
	u := pool.Usage{}
	if t.SizeBytes != nil {
		u.SizeBytes = *t.SizeBytes
	}
	if t.EpisodesOwned != nil {
		u.EpisodesOwned = *t.EpisodesOwned
	}
	if t.EpisodesMonitored != nil {
		u.EpisodesMonitored = *t.EpisodesMonitored
	}
	return u, true
}
