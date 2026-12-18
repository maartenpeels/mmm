package tmdb

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAuthStyles(t *testing.T) {
	var gotQuery, gotHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery, gotHeader = r.URL.Query().Get("api_key"), r.Header.Get("Authorization")
		io.WriteString(w, `{}`)
	}))
	defer srv.Close()
	ctx := context.Background()

	(&Client{APIKey: "v3key", URL: srv.URL}).Ping(ctx)
	if gotQuery != "v3key" || gotHeader != "" {
		t.Errorf("v3: query %q header %q", gotQuery, gotHeader)
	}
	(&Client{APIKey: "eyJtoken", URL: srv.URL}).Ping(ctx)
	if gotQuery != "" || gotHeader != "Bearer eyJtoken" {
		t.Errorf("v4: query %q header %q", gotQuery, gotHeader)
	}
}

func TestDetails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tv/5" || r.URL.Query().Get("append_to_response") != "external_ids" {
			t.Errorf("request %s", r.URL)
		}
		io.WriteString(w, `{"id":5,"name":"Five","first_air_date":"2021-06-01","seasons":[{"season_number":0,"episode_count":2},{"season_number":1,"episode_count":8}],
			"last_episode_to_air":{"season_number":1,"episode_number":8},"external_ids":{"tvdb_id":99,"imdb_id":"tt5"}}`)
	}))
	defer srv.Close()

	d, err := (&Client{APIKey: "k", URL: srv.URL}).Details(context.Background(), 5)
	if err != nil {
		t.Fatal(err)
	}
	if d.Year() != 2021 || d.SeasonEpisodes(1) != 8 || d.SeasonEpisodes(3) != 0 || *d.ExternalIDs.TVDBID != 99 || d.LastEpisodeToAir.EpisodeNumber != 8 {
		t.Errorf("decoded: %+v", d)
	}
	if (Details{}).Year() != 0 {
		t.Error("unknown air date should be year 0")
	}
}

func TestRelatedAndFind(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tv/1/recommendations":
			io.WriteString(w, `{"results":[{"id":2,"name":"Two"}]}`)
		case "/tv/1/similar":
			io.WriteString(w, `{"results":[{"id":3,"name":"Three"},{"id":4,"name":"Four"}]}`)
		case "/find/77":
			if r.URL.Query().Get("external_source") != "tvdb_id" {
				t.Errorf("find query: %s", r.URL.RawQuery)
			}
			io.WriteString(w, `{"tv_results":[{"id":9}]}`)
		case "/find/0":
			io.WriteString(w, `{"tv_results":[]}`)
		}
	}))
	defer srv.Close()
	c := &Client{APIKey: "k", URL: srv.URL}
	ctx := context.Background()

	recs, sim, err := c.Related(ctx, 1)
	if err != nil || len(recs) != 1 || len(sim) != 2 {
		t.Fatalf("related: %v %v %v", recs, sim, err)
	}
	if id, err := c.FindByTVDB(ctx, "77"); err != nil || id != 9 {
		t.Errorf("find: %d %v", id, err)
	}
	if id, err := c.FindByTVDB(ctx, "0"); err != nil || id != 0 {
		t.Errorf("find none: %d %v", id, err)
	}
}
