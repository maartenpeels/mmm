// Package tmdb is a client for the TV endpoints of The Movie Database API.
package tmdb

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/maartenpeels/mmm/discover/internal/httpjson"
)

const DefaultURL = "https://api.themoviedb.org/3"

// Client accepts either a v3 API key or a v4 read access token.
type Client struct {
	APIKey string
	// URL overrides DefaultURL.
	URL  string
	HTTP *http.Client
}

func (c *Client) get(ctx context.Context, path string, q url.Values, out any) error {
	if q == nil {
		q = url.Values{}
	}
	header := http.Header{}
	// v4 read access tokens are JWTs and go in a header; v3 keys go in the query.
	if strings.HasPrefix(c.APIKey, "eyJ") {
		header.Set("Authorization", "Bearer "+c.APIKey)
	} else {
		q.Set("api_key", c.APIKey)
	}
	base := c.URL
	if base == "" {
		base = DefaultURL
	}
	if err := httpjson.Do(ctx, c.HTTP, http.MethodGet, strings.TrimRight(base, "/")+path+"?"+q.Encode(), header, nil, out); err != nil {
		return fmt.Errorf("tmdb: %w", err)
	}
	return nil
}

type Show struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// Related returns TMDB's recommendations and similar shows for a series.
func (c *Client) Related(ctx context.Context, id int) (recommendations, similar []Show, err error) {
	var r, s struct {
		Results []Show `json:"results"`
	}
	if err := c.get(ctx, fmt.Sprintf("/tv/%d/recommendations", id), nil, &r); err != nil {
		return nil, nil, err
	}
	if err := c.get(ctx, fmt.Sprintf("/tv/%d/similar", id), nil, &s); err != nil {
		return nil, nil, err
	}
	return r.Results, s.Results, nil
}

type EpisodeRef struct {
	SeasonNumber  int `json:"season_number"`
	EpisodeNumber int `json:"episode_number"`
}

type Genre struct {
	Name string `json:"name"`
}

type Season struct {
	SeasonNumber int `json:"season_number"`
	EpisodeCount int `json:"episode_count"`
}

type Details struct {
	ID               int         `json:"id"`
	Name             string      `json:"name"`
	FirstAirDate     string      `json:"first_air_date"`
	OriginalLanguage string      `json:"original_language"`
	VoteAverage      float64     `json:"vote_average"`
	VoteCount        int         `json:"vote_count"`
	NumberOfEpisodes int         `json:"number_of_episodes"`
	Genres           []Genre     `json:"genres"`
	Seasons          []Season    `json:"seasons"`
	LastEpisodeToAir *EpisodeRef `json:"last_episode_to_air"`
	ExternalIDs      struct {
		TVDBID *int   `json:"tvdb_id"`
		IMDbID string `json:"imdb_id"`
	} `json:"external_ids"`
}

// Year is the first air year, or 0 when unknown.
func (d Details) Year() int {
	var y int
	fmt.Sscanf(d.FirstAirDate, "%4d", &y)
	return y
}

// SeasonEpisodes is the episode count of a season, or 0 when unknown.
func (d Details) SeasonEpisodes(n int) int {
	for _, s := range d.Seasons {
		if s.SeasonNumber == n {
			return s.EpisodeCount
		}
	}
	return 0
}

// Details fetches a series including its external ids.
func (c *Client) Details(ctx context.Context, id int) (Details, error) {
	var d Details
	err := c.get(ctx, fmt.Sprintf("/tv/%d", id), url.Values{"append_to_response": {"external_ids"}}, &d)
	return d, err
}

// FindByTVDB maps a TVDB series id to a TMDB id, or 0 when there is none.
func (c *Client) FindByTVDB(ctx context.Context, tvdbID string) (int, error) {
	var out struct {
		TVResults []Show `json:"tv_results"`
	}
	if err := c.get(ctx, "/find/"+url.PathEscape(tvdbID), url.Values{"external_source": {"tvdb_id"}}, &out); err != nil {
		return 0, err
	}
	if len(out.TVResults) == 0 {
		return 0, nil
	}
	return out.TVResults[0].ID, nil
}

// Ping checks that the key works.
func (c *Client) Ping(ctx context.Context) error {
	return c.get(ctx, "/configuration", nil, nil)
}
