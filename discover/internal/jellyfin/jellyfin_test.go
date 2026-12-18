package jellyfin

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func TestAuthHeaderAndUsers(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); !strings.Contains(got, `Token="key"`) {
			t.Errorf("auth header: %q", got)
		}
		io.WriteString(w, `[{"Id":"u1","Name":"me"}]`)
	}))
	defer srv.Close()

	users, err := (&Client{URL: srv.URL, APIKey: "key"}).Users(context.Background())
	if err != nil || len(users) != 1 || users[0].Name != "me" {
		t.Fatalf("got %v, %v", users, err)
	}
}

func TestEpisodesPages(t *testing.T) {
	const total = pageSize + 5
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("IncludeItemTypes") != "Episode" || q.Get("userId") != "u1" {
			t.Errorf("query: %v", q)
		}
		start, _ := strconv.Atoi(q.Get("StartIndex"))
		n := min(pageSize, total-start)
		items := make([]string, n)
		for i := range items {
			items[i] = fmt.Sprintf(`{"Id":"e%d","SeriesId":"s","ParentIndexNumber":1,"UserData":{"Played":true}}`, start+i)
		}
		fmt.Fprintf(w, `{"Items":[%s],"TotalRecordCount":%d}`, strings.Join(items, ","), total)
	}))
	defer srv.Close()

	eps, err := (&Client{URL: srv.URL}).Episodes(context.Background(), "u1")
	if err != nil || len(eps) != total {
		t.Fatalf("got %d episodes, %v", len(eps), err)
	}
	if !eps[0].UserData.Played || *eps[0].ParentIndexNumber != 1 {
		t.Errorf("decoded: %+v", eps[0])
	}
}

func TestProviderIDIgnoresCase(t *testing.T) {
	i := Item{ProviderIDs: map[string]string{"tmdb": "1", "Tvdb": "2"}}
	if i.ProviderID("Tmdb") != "1" || i.ProviderID("tvdb") != "2" || i.ProviderID("Imdb") != "" {
		t.Errorf("lookups failed: %v", i.ProviderIDs)
	}
}

func TestCollectionExactNameAndChildren(t *testing.T) {
	var writes []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case r.Method != http.MethodGet:
			writes = append(writes, r.Method+" "+r.URL.Path+" "+q.Get("Ids"))
		case q.Get("IncludeItemTypes") == "BoxSet":
			io.WriteString(w, `{"Items":[{"Id":"c0","Name":"Discover More"},{"Id":"c1","Name":"Discover"}],"TotalRecordCount":2}`)
		case q.Get("ParentId") == "c1":
			io.WriteString(w, `{"Items":[{"Id":"s1"},{"Id":"s2"}],"TotalRecordCount":2}`)
		default:
			t.Errorf("unexpected %s", r.URL)
		}
	}))
	defer srv.Close()
	c := &Client{URL: srv.URL}
	ctx := context.Background()

	id, items, err := c.Collection(ctx, "Discover")
	if err != nil || id != "c1" || strings.Join(items, ",") != "s1,s2" {
		t.Fatalf("got %q %v %v", id, items, err)
	}
	c.AddToCollection(ctx, "c1", []string{"s3", "s4"})
	c.RemoveFromCollection(ctx, "c1", []string{"s1"})
	want := []string{"POST /Collections/c1/Items s3,s4", "DELETE /Collections/c1/Items s1"}
	if strings.Join(writes, "|") != strings.Join(want, "|") {
		t.Errorf("writes: %v", writes)
	}
}
