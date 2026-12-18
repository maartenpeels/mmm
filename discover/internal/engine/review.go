package engine

import (
	"errors"
	"fmt"
	"time"

	"github.com/maartenpeels/mmm/discover/internal/pool"
	"github.com/maartenpeels/mmm/discover/internal/scryer"
	"github.com/maartenpeels/mmm/discover/internal/state"
)

// reviewPool promotes liked shows and rejects abandoned ones.
func (r *run) reviewPool() {
	for _, e := range r.state.Pool() {
		status, reason := r.cfg.Rules.Classify(r.signals(e), r.now)
		var err error
		switch status {
		case state.Promoted:
			err = r.promote(e, reason)
		case state.Rejected:
			err = r.reject(e, reason)
		default:
			continue
		}
		if err != nil {
			r.log.Error("review pool", "show", e.Name, "err", err)
			continue
		}
		e.Set(status, reason, r.now)
	}
}

// promote turns a pool show into a normal one: everything monitored, the
// normal quality profile, no tag, and a search for the rest.
func (r *run) promote(e *state.Entry, reason string) error {
	return r.act("promote", func() error {
		if err := r.scryer.SetMonitoring(r.ctx, e.ScryerID, scryer.MonitorAllEpisodes, r.promoteProfile); err != nil {
			return err
		}
		t, err := r.scryer.Title(r.ctx, e.ScryerID)
		if err != nil {
			return err
		}
		if t == nil {
			return fmt.Errorf("title %s disappeared", e.ScryerID)
		}
		if ids := t.EpisodeIDs(); len(ids) > 0 {
			if err := r.scryer.SetEpisodesMonitored(r.ctx, ids, true); err != nil {
				return err
			}
		}
		if t.HasTag(r.cfg.Tag) {
			if err := r.scryer.RemoveTag(r.ctx, e.ScryerID, r.cfg.Tag); err != nil {
				return err
			}
		}
		return r.scryer.Search(r.ctx, e.ScryerID)
	}, "show", e.Name, "reason", reason)
}

func (r *run) reject(e *state.Entry, reason string) error {
	if _, ok := r.titles[e.ScryerID]; !ok {
		r.log.Info("rejected", "show", e.Name, "reason", reason)
		return nil
	}
	return r.delete(e, "reject", reason)
}

// delete removes a show and its files, but only one that still carries the
// Discover tag, so a show someone kept by hand is never deleted.
func (r *run) delete(e *state.Entry, verb, reason string) error {
	if t, ok := r.titles[e.ScryerID]; !ok || !t.HasTag(r.cfg.Tag) {
		return fmt.Errorf("refusing to delete %q: not a tagged Discover title", e.Name)
	}
	return r.act(verb+" and delete files", func() error {
		return r.scryer.DeleteTitle(r.ctx, e.ScryerID)
	}, "show", e.Name, "reason", reason)
}

// finishSetup retries setup for shows whose episode list wasn't ready yet.
func (r *run) finishSetup() {
	for _, e := range r.state.Pool() {
		if e.SetupDone {
			continue
		}
		if err := r.setup(e); err != nil {
			r.log.Error("set up show", "show", e.Name, "err", err)
		}
	}
}

// setup monitors the wanted episodes and starts a search. With an episode
// scope that needs Scryer's episode list, which only exists once Scryer has
// fetched metadata; until then setup is retried on later runs.
func (r *run) setup(e *state.Entry) error {
	if scope := r.cfg.Rules.Scope; scope.Kind == pool.Episodes {
		t, err := r.scryer.Title(r.ctx, e.ScryerID)
		if err != nil || t == nil {
			return err
		}
		eps := t.SeasonEpisodes(1)
		if len(eps) == 0 {
			r.log.Info("waiting for episode list", "show", e.Name)
			return nil
		}
		eps = eps[:min(len(eps), scope.Count)]
		ids := make([]string, len(eps))
		for i, ep := range eps {
			ids[i] = ep.ID
		}
		err = r.act("monitor first episodes", func() error {
			return r.scryer.SetEpisodesMonitored(r.ctx, ids, true)
		}, "show", e.Name, "episodes", len(ids))
		if err != nil {
			return err
		}
	}
	err := r.act("search", func() error { return r.search(e.ScryerID) }, "show", e.Name)
	if err == nil {
		e.SetupDone = true
	}
	return err
}

func (r *run) search(id string) error {
	for attempt := 1; ; attempt++ {
		err := r.scryer.Search(r.ctx, id)
		if !errors.Is(err, scryer.ErrSearchBusy) || attempt == searchAttempts {
			return err
		}
		select {
		case <-r.ctx.Done():
			return r.ctx.Err()
		case <-time.After(r.SearchRetry):
		}
	}
}
