// Package engine runs one Discover pass: review the pool, finish setting up
// new shows, recommend and add new ones within budget, and keep the media
// server collection in sync.
package engine

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/maartenpeels/mmm/discover/internal/config"
	"github.com/maartenpeels/mmm/discover/internal/jellyfin"
	"github.com/maartenpeels/mmm/discover/internal/scryer"
	"github.com/maartenpeels/mmm/discover/internal/state"
	"github.com/maartenpeels/mmm/discover/internal/tmdb"
)

// Scryer is the media manager that downloads and deletes shows.
type Scryer interface {
	QualityProfiles(ctx context.Context) (map[string]string, error)
	TagDefined(ctx context.Context, label string) (bool, error)
	CreateTag(ctx context.Context, label, description string) error
	Titles(ctx context.Context, tag string) ([]scryer.Title, error)
	Title(ctx context.Context, id string) (*scryer.Title, error)
	AddSeries(ctx context.Context, s scryer.NewSeries) (scryer.Added, error)
	SetEpisodesMonitored(ctx context.Context, ids []string, monitored bool) error
	SetMonitoring(ctx context.Context, titleID, monitorType, qualityProfileID string) error
	RemoveTag(ctx context.Context, titleID, tag string) error
	Search(ctx context.Context, titleID string) error
	DeleteTitle(ctx context.Context, id string) error
}

// MediaServer provides watch history and holds the Discover collection.
type MediaServer interface {
	Users(ctx context.Context) ([]jellyfin.User, error)
	Series(ctx context.Context, userID string) ([]jellyfin.Item, error)
	Episodes(ctx context.Context, userID string) ([]jellyfin.Item, error)
	Collection(ctx context.Context, name string) (string, []string, error)
	CreateCollection(ctx context.Context, name string, itemIDs []string) error
	AddToCollection(ctx context.Context, collectionID string, itemIDs []string) error
	RemoveFromCollection(ctx context.Context, collectionID string, itemIDs []string) error
}

// Metadata provides related shows and show details.
type Metadata interface {
	Related(ctx context.Context, id int) (recommendations, similar []tmdb.Show, err error)
	Details(ctx context.Context, id int) (tmdb.Details, error)
	FindByTVDB(ctx context.Context, tvdbID string) (int, error)
}

type Engine struct {
	cfg      config.Config
	scryer   Scryer
	media    MediaServer
	metadata Metadata
	log      *slog.Logger
	// Now is the clock; tests replace it.
	Now func() time.Time
	// SearchRetry is the wait between attempts while another search runs.
	SearchRetry time.Duration
}

// searchAttempts with the default SearchRetry waits up to five minutes.
const searchAttempts = 15

func New(cfg config.Config, s Scryer, m MediaServer, md Metadata, log *slog.Logger) *Engine {
	return &Engine{cfg: cfg, scryer: s, media: m, metadata: md, log: log, Now: time.Now, SearchRetry: 20 * time.Second}
}

// Run does one full pass. In dry-run mode it reads everything, logs every
// change it would make, and changes nothing, including its own state file.
func (e *Engine) Run(ctx context.Context) error {
	st, err := state.Load(e.cfg.StatePath)
	if err != nil {
		return err
	}
	// Changes in Scryer that can't be recorded would be lost, so prove the
	// state can be written before making any.
	if !e.cfg.DryRun {
		if err := st.Save(e.cfg.StatePath); err != nil {
			return err
		}
	}
	r := &run{Engine: e, ctx: ctx, now: e.Now(), state: st}
	if err := r.resolveProfiles(); err != nil {
		return err
	}
	if err := r.ensureTag(); err != nil {
		return err
	}
	if err := r.loadLibrary(); err != nil {
		return err
	}
	if err := r.loadWatchHistory(); err != nil {
		return err
	}

	r.reviewPool()
	r.finishSetup()
	if err := r.fill(); err != nil {
		e.log.Error("fill pool", "err", err)
	}
	if err := r.syncCollection(); err != nil {
		e.log.Error("sync collection", "err", err)
	}

	if e.cfg.DryRun {
		return nil
	}
	return st.Save(e.cfg.StatePath)
}

// run holds what one pass has learned so far.
type run struct {
	*Engine
	ctx   context.Context
	now   time.Time
	state *state.State

	discoverProfile string
	promoteProfile  string

	// titles is every Scryer title by id; inLibrary is every TMDB id known
	// to Scryer or the media server.
	titles    map[string]scryer.Title
	inLibrary map[int]bool
	history   watchHistory
}

// act runs a change, or only logs it in dry-run mode.
func (r *run) act(msg string, fn func() error, args ...any) error {
	if r.cfg.DryRun {
		r.log.Info("dry run: would "+msg, args...)
		return nil
	}
	r.log.Info(msg, args...)
	return fn()
}

func (r *run) resolveProfiles() error {
	profiles, err := r.scryer.QualityProfiles(r.ctx)
	if err != nil {
		return err
	}
	var ok bool
	if r.discoverProfile, ok = profiles[r.cfg.QualityProfile]; !ok {
		return fmt.Errorf("scryer has no quality profile %q", r.cfg.QualityProfile)
	}
	if r.cfg.PromoteQualityProfile != "" {
		if r.promoteProfile, ok = profiles[r.cfg.PromoteQualityProfile]; !ok {
			return fmt.Errorf("scryer has no quality profile %q", r.cfg.PromoteQualityProfile)
		}
	}
	return nil
}

func (r *run) ensureTag() error {
	ok, err := r.scryer.TagDefined(r.ctx, r.cfg.Tag)
	if err != nil || ok {
		return err
	}
	return r.act("create tag", func() error {
		return r.scryer.CreateTag(r.ctx, r.cfg.Tag, "Managed by Discover: shows on trial")
	}, "tag", r.cfg.Tag)
}
