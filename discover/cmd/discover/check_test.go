package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/maartenpeels/mmm/discover/internal/config"
	"github.com/maartenpeels/mmm/discover/internal/jellyfin"
	"github.com/maartenpeels/mmm/discover/internal/scryer"
	"github.com/maartenpeels/mmm/discover/internal/tmdb"
)

func fakeServices(t *testing.T, tagExists bool, created *bool) clients {
	sc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		q := string(b)
		switch {
		case strings.Contains(q, "qualityProfileSettings"):
			io.WriteString(w, `{"data":{"qualityProfileSettings":{"profiles":[{"id":"1","name":"Discover"}]}}}`)
		case strings.Contains(q, "titles("):
			io.WriteString(w, `{"data":{"titles":{"items":[{"id":"a","externalIds":[{"source":"tmdb","value":"5"}]}],"hasMore":false}}}`)
		case strings.Contains(q, "titleTagDefinitions"):
			if tagExists {
				io.WriteString(w, `{"data":{"titleTagDefinitions":[{"label":"discover"}]}}`)
			} else {
				io.WriteString(w, `{"data":{"titleTagDefinitions":[]}}`)
			}
		case strings.Contains(q, "createTitleTagDefinition"):
			*created = true
			io.WriteString(w, `{"data":{"createTitleTagDefinition":{"definition":{"id":"d"}}}}`)
		}
	}))
	jf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/System/Info":
			io.WriteString(w, `{"ServerName":"MMM","Version":"10.11.5"}`)
		case "/Users":
			io.WriteString(w, `[{"Id":"u1","Name":"me"}]`)
		}
	}))
	tm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{}`) }))
	t.Cleanup(func() { sc.Close(); jf.Close(); tm.Close() })
	return clients{
		scryer:   &scryer.Client{URL: sc.URL, APIKey: "k"},
		jellyfin: &jellyfin.Client{URL: jf.URL, APIKey: "k"},
		tmdb:     &tmdb.Client{URL: tm.URL, APIKey: "k"},
	}
}

func TestCheckAllGood(t *testing.T) {
	var created bool
	var out bytes.Buffer
	cfg := config.Config{QualityProfile: "Discover", Tag: "discover"}
	if err := check(context.Background(), &out, cfg, fakeServices(t, true, &created), false); err != nil {
		t.Fatalf("%v\n%s", err, &out)
	}
	for _, want := range []string{"1 titles, 1 with a TMDB id (id sources: tmdb)", "discover exists", "MMM 10.11.5", "me"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, &out)
		}
	}
}

func TestCheckReportsMissingProfile(t *testing.T) {
	var created bool
	var out bytes.Buffer
	cfg := config.Config{QualityProfile: "Nope", Tag: "discover"}
	if err := check(context.Background(), &out, cfg, fakeServices(t, true, &created), false); err == nil {
		t.Fatal("want a failure")
	}
	if !strings.Contains(out.String(), `FAIL  discover profile         "Nope" not found; profiles: Discover`) {
		t.Errorf("output:\n%s", &out)
	}
}

func TestCheckWriteCreatesTagOnlyWhenAsked(t *testing.T) {
	var created bool
	var out bytes.Buffer
	cfg := config.Config{QualityProfile: "Discover", Tag: "discover"}
	check(context.Background(), &out, cfg, fakeServices(t, false, &created), false)
	if created {
		t.Fatal("created the tag without --write")
	}
	check(context.Background(), &out, cfg, fakeServices(t, false, &created), true)
	if !created || !strings.Contains(out.String(), "created tag discover") {
		t.Fatalf("tag not created with --write:\n%s", &out)
	}
}
