// Package config reads Discover's settings from environment variables.
package config

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/maartenpeels/mmm/discover/internal/pool"
	"github.com/maartenpeels/mmm/discover/internal/recommend"
)

const GiB = 1 << 30

type Config struct {
	ScryerURL      string
	ScryerAPIKey   string
	JellyfinURL    string
	JellyfinAPIKey string
	TMDBAPIKey     string

	StatePath  string
	DryRun     bool
	RunAt      string
	RunOnStart bool
	Debug      bool

	Tag                   string
	CollectionName        string
	Users                 []string
	BudgetBytes           int64
	QualityProfile        string
	PromoteQualityProfile string
	AvgEpisodeBytes       int64
	MaxAddsPerRun         int

	Rules  pool.Rules
	Seeds  recommend.SeedOptions
	Filter recommend.Filter
}

// Load builds the config from lookup (normally os.LookupEnv) and reports
// every problem at once.
func Load(lookup func(string) (string, bool)) (Config, error) {
	r := reader{lookup: lookup}
	c := Config{
		ScryerURL:      r.required("SCRYER_URL"),
		ScryerAPIKey:   r.required("SCRYER_API_KEY"),
		JellyfinURL:    r.required("JELLYFIN_URL"),
		JellyfinAPIKey: r.required("JELLYFIN_API_KEY"),
		TMDBAPIKey:     r.required("TMDB_API_KEY"),

		StatePath:  r.str("DISCOVER_STATE_PATH", "/config/state.json"),
		DryRun:     r.boolean("DRY_RUN", true),
		RunAt:      r.str("DISCOVER_RUN_AT", "03:00"),
		RunOnStart: r.boolean("DISCOVER_RUN_ON_START", false),
		Debug:      r.boolean("DISCOVER_DEBUG", false),

		Tag:                   strings.ToLower(r.str("DISCOVER_TAG", "discover")),
		CollectionName:        r.str("DISCOVER_COLLECTION", "Discover"),
		Users:                 r.list("DISCOVER_JELLYFIN_USERS", nil),
		BudgetBytes:           r.gib("DISCOVER_BUDGET_GB", 300),
		QualityProfile:        r.required("DISCOVER_QUALITY_PROFILE"),
		PromoteQualityProfile: r.str("DISCOVER_PROMOTE_QUALITY_PROFILE", ""),
		AvgEpisodeBytes:       r.gib("DISCOVER_AVG_EPISODE_GB", 1.5),
		MaxAddsPerRun:         r.integer("DISCOVER_MAX_ADDS_PER_RUN", 3),

		Rules: pool.Rules{
			Scope:           r.scope("DISCOVER_SCOPE", "episodes:3"),
			PromoteEpisodes: r.integer("DISCOVER_PROMOTE_EPISODES", 2),
			RejectAfter:     r.days("DISCOVER_REJECT_DAYS", 14),
			MinAge:          r.days("DISCOVER_MIN_AGE_DAYS", 28),
			Cooldown:        r.days("DISCOVER_COOLDOWN_DAYS", 90),
		},
		Seeds: recommend.SeedOptions{
			HalfLife:      r.days("DISCOVER_SEED_HALF_LIFE_DAYS", 180),
			SeasonRatio:   r.float("DISCOVER_SEED_SEASON_RATIO", 0.8),
			FavoriteBoost: r.float("DISCOVER_FAVORITE_BOOST", 2),
		},
		Filter: recommend.Filter{
			MinRating:             r.float("DISCOVER_MIN_RATING", 7),
			MinVotes:              r.integer("DISCOVER_MIN_VOTES", 200),
			Languages:             r.list("DISCOVER_LANGUAGES", nil),
			ExcludeGenres:         r.list("DISCOVER_EXCLUDE_GENRES", []string{"Reality", "Kids", "Talk", "News", "Soap"}),
			RequireFinishedSeason: r.boolean("DISCOVER_REQUIRE_FINISHED_SEASON", true),
		},
	}
	if _, err := time.Parse("15:04", c.RunAt); err != nil {
		r.fail("DISCOVER_RUN_AT %q: want HH:MM", c.RunAt)
	}
	if c.Seeds.HalfLife <= 0 {
		r.fail("DISCOVER_SEED_HALF_LIFE_DAYS must be at least 1")
	}
	if c.MaxAddsPerRun < 1 {
		r.fail("DISCOVER_MAX_ADDS_PER_RUN must be at least 1")
	}
	if len(r.errs) > 0 {
		return c, fmt.Errorf("config:\n  %s", strings.Join(r.errs, "\n  "))
	}
	return c, nil
}

type reader struct {
	lookup func(string) (string, bool)
	errs   []string
}

func (r *reader) fail(format string, a ...any) { r.errs = append(r.errs, fmt.Sprintf(format, a...)) }

func (r *reader) str(key, def string) string {
	if v, ok := r.lookup(key); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return def
}

func (r *reader) required(key string) string {
	v := r.str(key, "")
	if v == "" {
		r.fail("%s is required", key)
	}
	return v
}

// parse reads key with fn, falling back to def when unset and recording an
// error mentioning want when fn fails.
func parse[T any](r *reader, key string, def T, want string, fn func(string) (T, error)) T {
	v := r.str(key, "")
	if v == "" {
		return def
	}
	out, err := fn(v)
	if err != nil {
		r.fail("%s %q: want %s", key, v, want)
		return def
	}
	return out
}

var errNegative = errors.New("negative")

func (r *reader) boolean(key string, def bool) bool {
	return parse(r, key, def, "true or false", strconv.ParseBool)
}

func (r *reader) integer(key string, def int) int {
	return parse(r, key, def, "a whole number", func(v string) (int, error) {
		n, err := strconv.Atoi(v)
		if err == nil && n < 0 {
			err = errNegative
		}
		return n, err
	})
}

func (r *reader) float(key string, def float64) float64 {
	return parse(r, key, def, "a number", func(v string) (float64, error) {
		f, err := strconv.ParseFloat(v, 64)
		if err == nil && f < 0 {
			err = errNegative
		}
		return f, err
	})
}

func (r *reader) gib(key string, def float64) int64 { return int64(r.float(key, def) * GiB) }

func (r *reader) days(key string, def int) time.Duration {
	return time.Duration(r.integer(key, def)) * 24 * time.Hour
}

func (r *reader) scope(key, def string) pool.Scope {
	s, err := pool.ParseScope(r.str(key, def))
	if err != nil {
		r.fail("%s: %v", key, err)
	}
	return s
}

func (r *reader) list(key string, def []string) []string {
	v, ok := r.lookup(key)
	if !ok {
		return def
	}
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
