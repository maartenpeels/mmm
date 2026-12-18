package scryer

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

type call struct {
	Query string
	Vars  map[string]any
}

// server answers each GraphQL request with the next canned response and
// records what was sent.
func server(t *testing.T, responses ...string) (*Client, *[]call) {
	t.Helper()
	var calls []call
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/graphql" || r.Header.Get("Authorization") != "Bearer key" {
			t.Errorf("request %s with auth %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		var c call
		json.NewDecoder(r.Body).Decode(&struct {
			Query     *string         `json:"query"`
			Variables *map[string]any `json:"variables"`
		}{&c.Query, &c.Vars})
		calls = append(calls, c)
		if len(responses) == 0 {
			t.Fatalf("unexpected request: %s", c.Query)
		}
		io.WriteString(w, responses[0])
		responses = responses[1:]
	}))
	t.Cleanup(srv.Close)
	return &Client{URL: srv.URL + "/", APIKey: "key"}, &calls
}

func TestGraphQLErrorsBecomeError(t *testing.T) {
	c, _ := server(t, `{"errors":[{"message":"step up","extensions":{"code":"MFA_STEP_UP_REQUIRED"}},{"message":"other"}]}`)
	err := c.CreateTag(context.Background(), "discover", "")
	var e *Error
	if !errors.As(err, &e) || !reflect.DeepEqual(e.Messages, []string{"MFA_STEP_UP_REQUIRED: step up", "other"}) {
		t.Fatalf("got %v", err)
	}
}

func TestTitlesPagesAndFilters(t *testing.T) {
	c, calls := server(t,
		`{"data":{"titles":{"items":[{"id":"1","externalIds":[{"source":"tmdb","value":"42"}]}],"hasMore":true}}}`,
		`{"data":{"titles":{"items":[{"id":"2"}],"hasMore":false}}}`,
	)
	got, err := c.Titles(context.Background(), "discover")
	if err != nil || len(got) != 2 {
		t.Fatalf("got %v, %v", got, err)
	}
	if got[0].TMDBID() != 42 || got[1].TMDBID() != 0 {
		t.Errorf("tmdb ids: %d %d", got[0].TMDBID(), got[1].TMDBID())
	}
	if (*calls)[1].Vars["offset"] != float64(1) {
		t.Errorf("second page offset: %v", (*calls)[1].Vars)
	}
	if !strings.Contains(mustJSON((*calls)[0].Vars), `"tags":["discover"]`) {
		t.Errorf("tag filter missing: %v", (*calls)[0].Vars)
	}
}

func TestSeasonEpisodesOrderAndFilter(t *testing.T) {
	ti := Title{Collections: []Collection{
		{CollectionType: "SEASON", CollectionIndex: "1", Episodes: []Episode{
			{ID: "e10", EpisodeType: "STANDARD", EpisodeNumber: "10"},
			{ID: "e2", EpisodeType: "STANDARD", EpisodeNumber: "2"},
			{ID: "sp", EpisodeType: "SPECIAL", EpisodeNumber: "0"},
			{ID: "e1", EpisodeType: "STANDARD", EpisodeNumber: "1"},
		}},
		{CollectionType: "SEASON", CollectionIndex: "2", Episodes: []Episode{{ID: "s2e1", EpisodeType: "STANDARD", EpisodeNumber: "1"}}},
		{CollectionType: "SPECIALS", CollectionIndex: "0", Episodes: []Episode{{ID: "x"}}},
	}}
	var ids []string
	for _, e := range ti.SeasonEpisodes(1) {
		ids = append(ids, e.ID)
	}
	if want := []string{"e1", "e2", "e10"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("season 1: %v, want %v", ids, want)
	}
	if got := ti.EpisodeIDs(); len(got) != 5 {
		t.Errorf("all season episodes: %v", got)
	}
}

func TestAddSeriesInput(t *testing.T) {
	c, calls := server(t, `{"data":{"addTitle":{"title":{"id":"t9"},"metadataHydrationState":"PENDING"}}}`)
	got, err := c.AddSeries(context.Background(), NewSeries{
		Name: "Show", TMDBID: 5, TVDBID: "77", Year: 2024, Tags: []string{"discover"},
		QualityProfileID: "qp", MonitorType: MonitorAdvanced, Seasons: []int{1, 2},
	})
	if err != nil || got.ID != "t9" || got.Hydrated {
		t.Fatalf("got %+v, %v", got, err)
	}
	in := mustJSON((*calls)[0].Vars["input"])
	for _, want := range []string{`"tmdbId":5`, `"tvdbId":"77"`, `"facet":"SERIES"`, `"monitorType":"ADVANCED"`, `"seasonNumbers":[1,2]`, `"qualityProfileId":"qp"`} {
		if !strings.Contains(in, want) {
			t.Errorf("input %s lacks %s", in, want)
		}
	}
	if strings.Contains(in, "imdbId") {
		t.Errorf("empty imdb id should be left out: %s", in)
	}
}

func TestSetMonitoringClearsProfileWhenEmpty(t *testing.T) {
	c, calls := server(t, `{"data":{"updateTitle":{"id":"t"}}}`)
	if err := c.SetMonitoring(context.Background(), "t", MonitorAllEpisodes, ""); err != nil {
		t.Fatal(err)
	}
	if in := mustJSON((*calls)[0].Vars["input"]); !strings.Contains(in, `"qualityProfileId":null`) {
		t.Errorf("profile should be sent as null: %s", in)
	}
}

func TestDeleteTitleUsesPreview(t *testing.T) {
	c, calls := server(t,
		`{"data":{"deleteTitlePreview":{"fingerprint":"fp1","requiresTypedConfirmation":true,"typedConfirmationPrompt":"DELETE Show"}}}`,
		`{"data":{"deleteTitle":{"id":"t"}}}`,
	)
	if err := c.DeleteTitle(context.Background(), "t"); err != nil {
		t.Fatal(err)
	}
	in := mustJSON((*calls)[1].Vars["input"])
	for _, want := range []string{`"previewFingerprint":"fp1"`, `"typedConfirmation":"DELETE Show"`, `"deleteFilesOnDisk":true`} {
		if !strings.Contains(in, want) {
			t.Errorf("delete input %s lacks %s", in, want)
		}
	}
}

func TestDeleteTitleWithoutPromptFails(t *testing.T) {
	c, calls := server(t, `{"data":{"deleteTitlePreview":{"fingerprint":"fp","requiresTypedConfirmation":true,"typedConfirmationPrompt":null}}}`)
	if err := c.DeleteTitle(context.Background(), "t"); err == nil {
		t.Fatal("want an error")
	}
	if len(*calls) != 1 {
		t.Error("must not send the delete without a confirmation")
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestSearchReportsBusy(t *testing.T) {
	c, _ := server(t, `{"errors":[{"message":"validation: Another search is running. Wait for it to finish or cancel it before starting this search.","extensions":{"code":"VALIDATION_ERROR"}}]}`)
	if err := c.Search(context.Background(), "t1"); !errors.Is(err, ErrSearchBusy) {
		t.Fatalf("got %v", err)
	}
}
