package config

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/maartenpeels/mmm/discover/internal/pool"
)

func env(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func required() map[string]string {
	return map[string]string{
		"SCRYER_URL": "http://scryer:8080", "SCRYER_API_KEY": "s",
		"JELLYFIN_URL": "http://jellyfin:8096", "JELLYFIN_API_KEY": "j",
		"TMDB_API_KEY": "t", "DISCOVER_QUALITY_PROFILE": "Discover",
	}
}

func TestDefaults(t *testing.T) {
	c, err := Load(env(required()))
	if err != nil {
		t.Fatal(err)
	}
	if !c.DryRun {
		t.Error("dry run must default to on")
	}
	if c.Rules.Scope != (pool.Scope{Kind: pool.Episodes, Count: 3}) || c.BudgetBytes != 300*GiB || c.AvgEpisodeBytes != GiB*3/2 {
		t.Errorf("scope %v budget %d avg %d", c.Rules.Scope, c.BudgetBytes, c.AvgEpisodeBytes)
	}
	if c.Rules.Cooldown != 90*24*time.Hour || c.Seeds.HalfLife != 180*24*time.Hour {
		t.Errorf("durations: %v %v", c.Rules.Cooldown, c.Seeds.HalfLife)
	}
	if !reflect.DeepEqual(c.Filter.ExcludeGenres, []string{"Reality", "Kids", "Talk", "News", "Soap"}) || c.Users != nil {
		t.Errorf("lists: %v %v", c.Filter.ExcludeGenres, c.Users)
	}
}

func TestOverrides(t *testing.T) {
	m := required()
	m["DRY_RUN"] = "false"
	m["DISCOVER_SCOPE"] = "seasons:2"
	m["DISCOVER_BUDGET_GB"] = "50"
	m["DISCOVER_LANGUAGES"] = " en , nl ,"
	m["DISCOVER_EXCLUDE_GENRES"] = ""
	m["DISCOVER_TAG"] = "Trial"
	c, err := Load(env(m))
	if err != nil {
		t.Fatal(err)
	}
	if c.DryRun || c.Rules.Scope.Kind != pool.Seasons || c.BudgetBytes != 50*GiB || c.Tag != "trial" {
		t.Errorf("got %+v", c)
	}
	if !reflect.DeepEqual(c.Filter.Languages, []string{"en", "nl"}) || len(c.Filter.ExcludeGenres) != 0 {
		t.Errorf("an empty exclude list means none: %v %v", c.Filter.Languages, c.Filter.ExcludeGenres)
	}
}

func TestReportsAllProblems(t *testing.T) {
	_, err := Load(env(map[string]string{
		"DISCOVER_SCOPE": "movies:1", "DISCOVER_BUDGET_GB": "-1", "DRY_RUN": "maybe", "DISCOVER_RUN_AT": "3am",
	}))
	if err == nil {
		t.Fatal("want an error")
	}
	for _, want := range []string{"SCRYER_URL is required", "TMDB_API_KEY is required", "DISCOVER_QUALITY_PROFILE is required",
		"DISCOVER_SCOPE", "DISCOVER_BUDGET_GB", "DRY_RUN", "DISCOVER_RUN_AT"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q:\n%v", want, err)
		}
	}
}
