# Discover

Recommends series from your Jellyfin watch history and downloads the start of
each one through Scryer into a size-capped pool. Shows you like are promoted to
your normal library; shows you drop or ignore are deleted to make room.

## How it works

Every night (`DISCOVER_RUN_AT`):

1. **Review the pool.** A show on trial is *promoted* when it is favorited or
   you watched `DISCOVER_PROMOTE_EPISODES` episodes: all episodes get
   monitored, it moves to the normal quality profile and loses the tag. It is
   *rejected* when you watched some but stopped for `DISCOVER_REJECT_DAYS`, or
   deleted it yourself; rejected shows are deleted and never suggested again.
   Removing the tag in Scryer by hand counts as keeping it.
2. **Recommend.** Series where you watched most of a season are seeds,
   weighted by how recently you watched them (half as much every
   `DISCOVER_SEED_HALF_LIFE_DAYS`); favorites count extra. TMDB's
   recommendations and similar shows for each seed are ranked by the combined
   weight of the seeds pointing at them, then filtered.
3. **Fill.** The best candidates are added to Scryer with the `discover` tag
   and the Discover quality profile, downloading only `DISCOVER_SCOPE`, until
   the pool reaches `DISCOVER_BUDGET_GB`. If a candidate doesn't fit, shows
   nobody has started and that are at least `DISCOVER_MIN_AGE_DAYS` old are
   evicted, oldest first. Evicted shows may come back after
   `DISCOVER_COOLDOWN_DAYS`.
4. **Collection.** A Jellyfin collection (`DISCOVER_COLLECTION`) holds the
   pool shows, so they are easy to find in Jellyfin and Infuse.

Discover only changes or deletes Scryer titles that it added and that still
carry its tag.

## Setup

1. In Scryer, create a quality profile for trial shows (e.g. 1080p with
   upgrades off) and an API key (Settings → Profile → API keys). If
   Settings → Security requires MFA step-up for configuration changes, API
   keys can't add shows.
2. In Jellyfin, create an API key (Dashboard → API keys).
3. Get a free TMDB API key (themoviedb.org → Settings → API).
4. In the Portainer stack's environment variables, set `SCRYER_API_KEY`,
   `JELLYFIN_API_KEY`, `TMDB_API_KEY` and `DISCOVER_QUALITY_PROFILE`, plus
   `DISCOVER_RUN_ON_START=true` for a first look.
5. Deploy. The container log starts with a check of every key, the quality
   profiles and the state folder, followed by a dry run listing what it
   would add. If Docker created `config/discover`, it belongs to root and the
   check reports it as not writable: give it to the stack's user.
6. When the log looks right, set `DISCOVER_DRY_RUN=false` (and
   `DISCOVER_RUN_ON_START` back to `false`) and redeploy.

## Settings

`docker-compose.yml` passes the most common settings through as stack
variables; dry run is `DISCOVER_DRY_RUN` there. To change another setting,
add it to the service's `environment` list.

| Variable | Default | Meaning |
|---|---|---|
| `SCRYER_URL`, `SCRYER_API_KEY` | required | Scryer address and API key |
| `JELLYFIN_URL`, `JELLYFIN_API_KEY` | required | Jellyfin address and API key |
| `TMDB_API_KEY` | required | TMDB v3 key or v4 read access token |
| `DISCOVER_QUALITY_PROFILE` | required | Scryer profile for trial shows |
| `DISCOVER_PROMOTE_QUALITY_PROFILE` | library default | Profile for promoted shows |
| `DRY_RUN` | `true` | Log changes instead of making them |
| `DISCOVER_RUN_AT` | `03:00` | Daily run time, in `TZ` |
| `DISCOVER_RUN_ON_START` | `false` | Also run once at startup |
| `DISCOVER_BUDGET_GB` | `300` | Size cap for the pool |
| `DISCOVER_SCOPE` | `episodes:3` | `episodes:N` of season 1, `seasons:N`, or `all` |
| `DISCOVER_AVG_EPISODE_GB` | `1.5` | Size estimate per episode until files exist |
| `DISCOVER_MAX_ADDS_PER_RUN` | `3` | New shows per night |
| `DISCOVER_PROMOTE_EPISODES` | `2` | Episodes watched to promote |
| `DISCOVER_REJECT_DAYS` | `14` | Days without watching, after starting, to reject |
| `DISCOVER_MIN_AGE_DAYS` | `28` | Untouched shows are never evicted sooner |
| `DISCOVER_COOLDOWN_DAYS` | `90` | Before an evicted show may return |
| `DISCOVER_SEED_HALF_LIFE_DAYS` | `180` | How fast old watching counts less |
| `DISCOVER_SEED_SEASON_RATIO` | `0.8` | Share of a season watched to count as a seed |
| `DISCOVER_FAVORITE_BOOST` | `2` | Weight multiplier for favorites |
| `DISCOVER_MIN_RATING`, `DISCOVER_MIN_VOTES` | `7`, `200` | TMDB rating filter |
| `DISCOVER_LANGUAGES` | any | Original languages to allow, e.g. `en,nl` |
| `DISCOVER_EXCLUDE_GENRES` | `Reality,Kids,Talk,News,Soap` | TMDB genres to skip |
| `DISCOVER_REQUIRE_FINISHED_SEASON` | `true` | Skip shows whose first season is still airing |
| `DISCOVER_JELLYFIN_USERS` | all | Jellyfin users (names or ids) whose history counts |
| `DISCOVER_TAG`, `DISCOVER_COLLECTION` | `discover`, `Discover` | Scryer tag and Jellyfin collection name |
| `DISCOVER_STATE_PATH` | `/config/state.json` | Where Discover remembers what it added |
| `DISCOVER_DEBUG` | `false` | Log skipped candidates and why |

## Development

```bash
go test ./...
```

`internal/recommend` and `internal/pool` hold the decisions and have no I/O;
`internal/engine` runs a pass against the `Scryer`, `MediaServer` and
`Metadata` interfaces; `internal/scryer`, `internal/jellyfin` and
`internal/tmdb` are the API clients.
