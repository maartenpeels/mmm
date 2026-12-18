package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/maartenpeels/mmm/discover/internal/config"
)

// check verifies everything a run depends on and prints one line per item.
func check(ctx context.Context, w io.Writer, cfg config.Config, c clients, write bool) error {
	failed := false
	report := func(name string, err error, detail string) {
		if err != nil {
			failed = true
			fmt.Fprintf(w, "FAIL  %-24s %v\n", name, err)
			return
		}
		fmt.Fprintf(w, "ok    %-24s %s\n", name, detail)
	}

	profiles, err := c.scryer.QualityProfiles(ctx)
	report("scryer api key", err, cfg.ScryerURL)
	if err == nil {
		report("discover profile", profileExists(profiles, cfg.QualityProfile), cfg.QualityProfile)
		if cfg.PromoteQualityProfile != "" {
			report("promote profile", profileExists(profiles, cfg.PromoteQualityProfile), cfg.PromoteQualityProfile)
		}
	}

	titles, err := c.scryer.Titles(ctx, "")
	withTMDB, sources := 0, map[string]bool{}
	for _, t := range titles {
		if t.TMDBID() > 0 {
			withTMDB++
		}
		for _, x := range t.ExternalIDs {
			sources[x.Source] = true
		}
	}
	report("scryer titles", err, fmt.Sprintf("%d titles, %d with a TMDB id (id sources: %s)",
		len(titles), withTMDB, strings.Join(sorted(sources), ", ")))

	switch defined, err := c.scryer.TagDefined(ctx, cfg.Tag); {
	case err != nil:
		report("scryer tag", err, "")
	case defined:
		report("scryer tag", nil, cfg.Tag+" exists")
	case write:
		report("scryer write access", c.scryer.CreateTag(ctx, cfg.Tag, "Managed by Discover: shows on trial"), "created tag "+cfg.Tag)
	default:
		report("scryer tag", nil, cfg.Tag+" missing; run check --write to create it and test write access")
	}

	info, err := c.jellyfin.ServerInfo(ctx)
	report("jellyfin api key", err, info)
	if users, err := c.jellyfin.Users(ctx); err != nil {
		report("jellyfin users", err, "")
	} else {
		var names []string
		for _, u := range users {
			if len(cfg.Users) == 0 || containsFold(cfg.Users, u.Name) || containsFold(cfg.Users, u.ID) {
				names = append(names, u.Name)
			}
		}
		if len(names) == 0 {
			err = errors.New("no user matches DISCOVER_JELLYFIN_USERS")
		}
		report("jellyfin users", err, strings.Join(names, ", "))
	}

	report("tmdb api key", c.tmdb.Ping(ctx), "")

	dir := filepath.Dir(cfg.StatePath)
	report("state folder", writable(dir), dir)

	fmt.Fprintf(w, "\nscope %s, budget %d GB, dry run %t\n", cfg.Rules.Scope, cfg.BudgetBytes/config.GiB, cfg.DryRun)
	if failed {
		return errors.New("check failed")
	}
	return nil
}

func writable(dir string) error {
	f, err := os.CreateTemp(dir, ".discover-check-*")
	if err != nil {
		return fmt.Errorf("not writable by uid %d: %w", os.Getuid(), err)
	}
	f.Close()
	return os.Remove(f.Name())
}

func profileExists(profiles map[string]string, name string) error {
	if _, ok := profiles[name]; ok {
		return nil
	}
	names := make(map[string]bool, len(profiles))
	for n := range profiles {
		names[n] = true
	}
	return fmt.Errorf("%q not found; profiles: %s", name, strings.Join(sorted(names), ", "))
}

func sorted(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}
