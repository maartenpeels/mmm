// Package recommend turns watch history into ranked show candidates: watched
// series become weighted seeds, and shows related to many strong seeds rank
// highest.
package recommend

import (
	"math"
	"sort"
	"strings"
	"time"
)

// SeasonView is one user's progress through one season.
type SeasonView struct {
	Total, Played int
	LastPlayed    time.Time
}

// SeriesView is one user's view of one series.
type SeriesView struct {
	TMDBID   int
	Name     string
	Favorite bool
	Seasons  map[int]*SeasonView
}

type SeedOptions struct {
	// HalfLife is how long until a watched season counts half as much.
	HalfLife time.Duration
	// SeasonRatio is the share of a season that must be watched to count.
	SeasonRatio float64
	// FavoriteBoost multiplies the weight of favorites.
	FavoriteBoost float64
}

// Weight scores how strongly a series reflects current taste: its most
// recent mostly-watched season, decayed by age; favorites count at least
// fully and are then boosted.
func (o SeedOptions) Weight(s SeriesView, now time.Time) float64 {
	w := 0.0
	for n, sv := range s.Seasons {
		if n < 1 || sv.Total == 0 || float64(sv.Played)/float64(sv.Total) < o.SeasonRatio {
			continue
		}
		age := max(now.Sub(sv.LastPlayed), 0)
		w = math.Max(w, math.Pow(0.5, float64(age)/float64(o.HalfLife)))
	}
	if s.Favorite {
		w = math.Max(w, 1) * o.FavoriteBoost
	}
	return w
}

type Seed struct {
	TMDBID int
	Name   string
	Weight float64
}

// Seeds merges several users' views into one seed per series (the strongest
// weight wins) and drops series for which skip returns true. Strongest first.
func (o SeedOptions) Seeds(users []map[int]*SeriesView, now time.Time, skip func(tmdbID int) bool) []Seed {
	best := map[int]Seed{}
	for _, views := range users {
		for id, v := range views {
			if skip != nil && skip(id) {
				continue
			}
			if w := o.Weight(*v, now); w > best[id].Weight {
				best[id] = Seed{TMDBID: id, Name: v.Name, Weight: w}
			}
		}
	}
	out := make([]Seed, 0, len(best))
	for _, s := range best {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Weight != out[j].Weight {
			return out[i].Weight > out[j].Weight
		}
		return out[i].TMDBID < out[j].TMDBID
	})
	return out
}

type Show struct {
	ID   int
	Name string
}

// Related is what the metadata source says is like a seed.
type Related struct {
	Recommendations, Similar []Show
}

type Candidate struct {
	TMDBID int
	Name   string
	Score  float64
	// Because names up to three seeds that contributed most.
	Because []string
}

const similarFactor = 0.5

// Rank scores every related show by the weighted seeds pointing at it. A
// recommendation counts fully, a "similar" match half. Best first.
func Rank(seeds []Seed, related map[int]Related) []Candidate {
	type acc struct {
		Candidate
		from map[string]float64
	}
	byID := map[int]*acc{}
	add := func(show Show, seed Seed, factor float64) {
		a := byID[show.ID]
		if a == nil {
			a = &acc{Candidate: Candidate{TMDBID: show.ID, Name: show.Name}, from: map[string]float64{}}
			byID[show.ID] = a
		}
		a.Score += seed.Weight * factor
		a.from[seed.Name] += seed.Weight * factor
	}
	for _, s := range seeds {
		r := related[s.TMDBID]
		for _, show := range r.Recommendations {
			add(show, s, 1)
		}
		for _, show := range r.Similar {
			add(show, s, similarFactor)
		}
	}

	out := make([]Candidate, 0, len(byID))
	for _, a := range byID {
		a.Because = topKeys(a.from, 3)
		out = append(out, a.Candidate)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].TMDBID < out[j].TMDBID
	})
	return out
}

func topKeys(m map[string]float64, n int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if m[keys[i]] != m[keys[j]] {
			return m[keys[i]] > m[keys[j]]
		}
		return keys[i] < keys[j]
	})
	return keys[:min(n, len(keys))]
}

// Info is what the filter needs to know about a candidate.
type Info struct {
	Rating   float64
	Votes    int
	Language string
	Genres   []string
	// Season1Episodes is the number of episodes in season 1, 0 if unknown.
	Season1Episodes int
	// LastAiredSeason and LastAiredEpisode locate the latest aired episode;
	// LastAiredSeason is 0 when nothing has aired.
	LastAiredSeason, LastAiredEpisode int
}

// FinishedSeason reports whether at least season 1 has fully aired.
func (i Info) FinishedSeason() bool {
	if i.LastAiredSeason >= 2 {
		return true
	}
	return i.LastAiredSeason == 1 && i.Season1Episodes > 0 && i.LastAiredEpisode >= i.Season1Episodes
}

type Filter struct {
	MinRating             float64
	MinVotes              int
	Languages             []string
	ExcludeGenres         []string
	RequireFinishedSeason bool
}

// Reject returns why a candidate is skipped, or "" when it passes.
func (f Filter) Reject(i Info) string {
	switch {
	case i.Rating < f.MinRating:
		return "rating too low"
	case i.Votes < f.MinVotes:
		return "too few votes"
	case len(f.Languages) > 0 && !containsFold(f.Languages, i.Language):
		return "language " + i.Language
	}
	for _, g := range i.Genres {
		if containsFold(f.ExcludeGenres, g) {
			return "genre " + g
		}
	}
	if f.RequireFinishedSeason && !i.FinishedSeason() {
		return "no finished season yet"
	}
	return ""
}

func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}
