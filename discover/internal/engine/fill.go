package engine

import (
	"fmt"
	"strconv"

	"github.com/maartenpeels/mmm/discover/internal/config"
	"github.com/maartenpeels/mmm/discover/internal/pool"
	"github.com/maartenpeels/mmm/discover/internal/recommend"
	"github.com/maartenpeels/mmm/discover/internal/scryer"
	"github.com/maartenpeels/mmm/discover/internal/state"
	"github.com/maartenpeels/mmm/discover/internal/tmdb"
)

const (
	// maxDetailLookups bounds metadata calls per run.
	maxDetailLookups = 100
	// candidatesPerAdd is how many vetted candidates to collect per allowed
	// add, so a few that don't fit the budget can be skipped.
	candidatesPerAdd = 4
)

type pick struct {
	recommend.Candidate
	details tmdb.Details
	bytes   int64
}

// fill recommends new shows and adds the best ones that fit the budget,
// evicting untouched shows when that makes room.
func (r *run) fill() error {
	picks := r.candidates()

	var used int64
	var evictable []pool.Resident
	for _, e := range r.state.Pool() {
		u, ok := r.usage(e)
		if !ok {
			continue
		}
		b := pool.UsedBytes(*e, u)
		used += b
		if r.cfg.Rules.Evictable(*e, r.signals(e), r.now) {
			evictable = append(evictable, pool.Resident{Item: pool.Item{TMDBID: e.TMDBID, Bytes: b}, AddedAt: e.AddedAt})
		}
	}
	items := make([]pool.Item, len(picks))
	byID := make(map[int]pick, len(picks))
	for i, p := range picks {
		items[i] = pool.Item{TMDBID: p.TMDBID, Bytes: p.bytes}
		byID[p.TMDBID] = p
	}
	adds, evicts := pool.PlanFill(items, used, r.cfg.BudgetBytes, evictable, r.cfg.MaxAddsPerRun)
	r.log.Info("pool", "used_gb", gib(used), "budget_gb", gib(r.cfg.BudgetBytes),
		"candidates", len(picks), "adding", len(adds), "evicting", len(evicts))

	for _, id := range evicts {
		e := r.state.Entries[id]
		const reason = "untouched, making room"
		if err := r.delete(e, "evict", reason); err != nil {
			return err
		}
		e.Set(state.Evicted, reason, r.now)
	}
	for _, id := range adds {
		if err := r.add(byID[id]); err != nil {
			r.log.Error("add show", "show", byID[id].Name, "err", err)
		}
	}
	return nil
}

// candidates ranks related shows and vets the best eligible ones against
// the filters, best first.
func (r *run) candidates() []pick {
	seeds := r.cfg.Seeds.Seeds(r.history.perUser, r.now, func(id int) bool {
		e := r.state.Entries[id]
		return e != nil && e.Status == state.Pool
	})
	related := make(map[int]recommend.Related, len(seeds))
	for _, s := range seeds {
		recs, similar, err := r.metadata.Related(r.ctx, s.TMDBID)
		if err != nil {
			r.log.Warn("related shows", "seed", s.Name, "err", err)
			continue
		}
		related[s.TMDBID] = recommend.Related{Recommendations: shows(recs), Similar: shows(similar)}
	}

	var picks []pick
	lookups := 0
	for _, c := range recommend.Rank(seeds, related) {
		if lookups >= maxDetailLookups || len(picks) >= candidatesPerAdd*r.cfg.MaxAddsPerRun {
			break
		}
		if !r.cfg.Rules.Eligible(c.TMDBID, r.state, r.inLibrary, r.now) {
			continue
		}
		lookups++
		d, err := r.metadata.Details(r.ctx, c.TMDBID)
		if err != nil {
			r.log.Warn("show details", "show", c.Name, "err", err)
			continue
		}
		if why := r.cfg.Filter.Reject(info(d)); why != "" {
			r.log.Debug("skip", "show", d.Name, "why", why)
			continue
		}
		eps := r.cfg.Rules.Scope.EpisodeCount(d.SeasonEpisodes, d.NumberOfEpisodes)
		picks = append(picks, pick{Candidate: c, details: d, bytes: int64(eps) * r.cfg.AvgEpisodeBytes})
	}
	r.log.Info("recommend", "seeds", len(seeds), "vetted", lookups, "passed", len(picks))
	return picks
}

func (r *run) add(p pick) error {
	d := p.details
	scope := r.cfg.Rules.Scope
	s := scryer.NewSeries{
		Name:             d.Name,
		TMDBID:           d.ID,
		IMDbID:           d.ExternalIDs.IMDbID,
		Year:             d.Year(),
		Tags:             []string{r.cfg.Tag},
		QualityProfileID: r.discoverProfile,
	}
	if d.ExternalIDs.TVDBID != nil {
		s.TVDBID = strconv.Itoa(*d.ExternalIDs.TVDBID)
	}
	switch scope.Kind {
	case pool.Episodes:
		// Monitor nothing until the episode list exists; setup then picks
		// the first episodes.
		s.MonitorType = scryer.MonitorNone
	case pool.Seasons:
		s.MonitorType = scryer.MonitorAdvanced
		for n := 1; n <= scope.Count; n++ {
			s.Seasons = append(s.Seasons, n)
		}
	case pool.All:
		s.MonitorType = scryer.MonitorAllEpisodes
	}

	var added scryer.Added
	err := r.act("add", func() error {
		var err error
		added, err = r.scryer.AddSeries(r.ctx, s)
		return err
	}, "show", d.Name, "score", fmt.Sprintf("%.2f", p.Score), "because", p.Because, "estimate_gb", gib(p.bytes))
	if err != nil || r.cfg.DryRun {
		return err
	}

	e := &state.Entry{
		TMDBID: d.ID, ScryerID: added.ID, Name: d.Name, AddedAt: r.now,
		EstimateBytes: p.bytes, Score: p.Score, Because: p.Because,
	}
	e.Set(state.Pool, "", r.now)
	r.state.Entries[d.ID] = e
	if added.Hydrated {
		return r.setup(e)
	}
	return nil
}

func shows(in []tmdb.Show) []recommend.Show {
	out := make([]recommend.Show, len(in))
	for i, s := range in {
		out[i] = recommend.Show{ID: s.ID, Name: s.Name}
	}
	return out
}

func info(d tmdb.Details) recommend.Info {
	i := recommend.Info{
		Rating:          d.VoteAverage,
		Votes:           d.VoteCount,
		Language:        d.OriginalLanguage,
		Season1Episodes: d.SeasonEpisodes(1),
	}
	for _, g := range d.Genres {
		i.Genres = append(i.Genres, g.Name)
	}
	if last := d.LastEpisodeToAir; last != nil {
		i.LastAiredSeason, i.LastAiredEpisode = last.SeasonNumber, last.EpisodeNumber
	}
	return i
}

func gib(b int64) string { return fmt.Sprintf("%.1f", float64(b)/config.GiB) }
