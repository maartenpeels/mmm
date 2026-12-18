// Package scryer is a client for the parts of Scryer's GraphQL API that
// Discover uses. Field names follow the 0.23.3 schema.
package scryer

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/maartenpeels/mmm/discover/internal/httpjson"
)

type Client struct {
	URL    string
	APIKey string
	HTTP   *http.Client
}

// Error carries the GraphQL errors of a response.
type Error struct {
	Messages []string
}

func (e *Error) Error() string { return "scryer: " + strings.Join(e.Messages, "; ") }

func (c *Client) do(ctx context.Context, query string, vars map[string]any, out any) error {
	var resp struct {
		Data   any `json:"data"`
		Errors []struct {
			Message    string `json:"message"`
			Extensions struct {
				Code string `json:"code"`
			} `json:"extensions"`
		} `json:"errors"`
	}
	resp.Data = out
	header := http.Header{"Authorization": {"Bearer " + c.APIKey}}
	body := map[string]any{"query": query, "variables": vars}
	if err := httpjson.Do(ctx, c.HTTP, http.MethodPost, strings.TrimRight(c.URL, "/")+"/graphql", header, body, &resp); err != nil {
		return fmt.Errorf("scryer: %w", err)
	}
	if len(resp.Errors) == 0 {
		return nil
	}
	e := &Error{}
	for _, x := range resp.Errors {
		if x.Extensions.Code != "" {
			e.Messages = append(e.Messages, x.Extensions.Code+": "+x.Message)
		} else {
			e.Messages = append(e.Messages, x.Message)
		}
	}
	return e
}

type ExternalID struct {
	Source string `json:"source"`
	Kind   string `json:"kind"`
	Value  string `json:"value"`
}

type Episode struct {
	ID            string `json:"id"`
	EpisodeType   string `json:"episodeType"`
	EpisodeNumber string `json:"episodeNumber"`
}

type Collection struct {
	ID              string    `json:"id"`
	CollectionType  string    `json:"collectionType"`
	CollectionIndex string    `json:"collectionIndex"`
	Episodes        []Episode `json:"episodes"`
}

type Title struct {
	ID                string       `json:"id"`
	Name              string       `json:"name"`
	Tags              []string     `json:"tags"`
	ExternalIDs       []ExternalID `json:"externalIds"`
	SizeBytes         *int64       `json:"sizeBytes"`
	EpisodesOwned     *int         `json:"episodesOwned"`
	EpisodesMonitored *int         `json:"episodesMonitored"`
	// Collections is only filled by Client.Title.
	Collections []Collection `json:"collections"`
}

func (t Title) HasTag(tag string) bool {
	for _, x := range t.Tags {
		if strings.EqualFold(x, tag) {
			return true
		}
	}
	return false
}

// TMDBID returns the title's TMDB id, or 0. Scryer doesn't document its
// source names, so any source containing "tmdb" matches.
func (t Title) TMDBID() int {
	for _, e := range t.ExternalIDs {
		if strings.Contains(strings.ToLower(e.Source), "tmdb") {
			if id, err := strconv.Atoi(e.Value); err == nil {
				return id
			}
		}
	}
	return 0
}

// SeasonEpisodes returns the standard episodes of a season in airing order.
func (t Title) SeasonEpisodes(season int) []Episode {
	var eps []Episode
	for _, c := range t.Collections {
		if c.CollectionType != "SEASON" || c.CollectionIndex != strconv.Itoa(season) {
			continue
		}
		for _, e := range c.Episodes {
			if e.EpisodeType == "STANDARD" {
				eps = append(eps, e)
			}
		}
	}
	sort.SliceStable(eps, func(i, j int) bool { return episodeNumber(eps[i]) < episodeNumber(eps[j]) })
	return eps
}

// EpisodeIDs returns the ids of every episode in every season.
func (t Title) EpisodeIDs() []string {
	var ids []string
	for _, c := range t.Collections {
		if c.CollectionType == "SEASON" {
			for _, e := range c.Episodes {
				ids = append(ids, e.ID)
			}
		}
	}
	return ids
}

func episodeNumber(e Episode) float64 {
	f, err := strconv.ParseFloat(e.EpisodeNumber, 64)
	if err != nil {
		return 1e9
	}
	return f
}

const titleFields = `id name tags externalIds { source kind value } sizeBytes episodesOwned episodesMonitored`

// Titles lists every title, or only those carrying tag when it is non-empty.
func (c *Client) Titles(ctx context.Context, tag string) ([]Title, error) {
	const query = `query($filter: TitleCatalogFilterInput, $limit: Int, $offset: Int) {
		titles(filter: $filter, limit: $limit, offset: $offset) { items { ` + titleFields + ` } hasMore } }`
	var all []Title
	for offset := 0; ; {
		vars := map[string]any{"limit": 1000, "offset": offset}
		if tag != "" {
			vars["filter"] = map[string]any{"tags": []string{tag}}
		}
		var out struct {
			Titles struct {
				Items   []Title `json:"items"`
				HasMore bool    `json:"hasMore"`
			} `json:"titles"`
		}
		if err := c.do(ctx, query, vars, &out); err != nil {
			return nil, err
		}
		all = append(all, out.Titles.Items...)
		if !out.Titles.HasMore || len(out.Titles.Items) == 0 {
			return all, nil
		}
		offset += len(out.Titles.Items)
	}
}

// Title returns one title with its seasons and episodes, or nil if it is gone.
func (c *Client) Title(ctx context.Context, id string) (*Title, error) {
	const query = `query($id: ID!) { title(id: $id) { ` + titleFields + `
		collections { id collectionType collectionIndex episodes { id episodeType episodeNumber } } } }`
	var out struct {
		Title *Title `json:"title"`
	}
	if err := c.do(ctx, query, map[string]any{"id": id}, &out); err != nil {
		return nil, err
	}
	return out.Title, nil
}

// QualityProfiles maps profile names to ids.
func (c *Client) QualityProfiles(ctx context.Context) (map[string]string, error) {
	var out struct {
		Settings struct {
			Profiles []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"profiles"`
		} `json:"qualityProfileSettings"`
	}
	if err := c.do(ctx, `{ qualityProfileSettings { profiles { id name } } }`, nil, &out); err != nil {
		return nil, err
	}
	m := make(map[string]string, len(out.Settings.Profiles))
	for _, p := range out.Settings.Profiles {
		m[p.Name] = p.ID
	}
	return m, nil
}

func (c *Client) TagDefined(ctx context.Context, label string) (bool, error) {
	var out struct {
		Defs []struct {
			Label string `json:"label"`
		} `json:"titleTagDefinitions"`
	}
	if err := c.do(ctx, `{ titleTagDefinitions { label } }`, nil, &out); err != nil {
		return false, err
	}
	for _, d := range out.Defs {
		if strings.EqualFold(d.Label, label) {
			return true, nil
		}
	}
	return false, nil
}

func (c *Client) CreateTag(ctx context.Context, label, description string) error {
	const m = `mutation($input: CreateTitleTagDefinitionInput!) { createTitleTagDefinition(input: $input) { definition { id } } }`
	return c.do(ctx, m, input(map[string]any{"label": label, "description": description}), nil)
}

// MonitorType values accepted by Scryer.
const (
	MonitorNone        = "NONE"
	MonitorAdvanced    = "ADVANCED"
	MonitorAllEpisodes = "ALL_EPISODES"
)

type NewSeries struct {
	Name             string
	TMDBID           int
	TVDBID           string
	IMDbID           string
	Year             int
	Tags             []string
	QualityProfileID string
	MonitorType      string
	// Seasons is the season selection used with MonitorAdvanced.
	Seasons []int
}

func (n NewSeries) input() map[string]any {
	options := map[string]any{"qualityProfileId": n.QualityProfileID, "monitorType": n.MonitorType}
	if n.MonitorType == MonitorAdvanced {
		options["monitorSelection"] = map[string]any{"seasonNumbers": n.Seasons}
	}
	in := map[string]any{
		"name":      n.Name,
		"facet":     "SERIES",
		"monitored": true,
		"tags":      n.Tags,
		"tmdbId":    n.TMDBID,
		"options":   options,
	}
	if n.TVDBID != "" {
		in["tvdbId"] = n.TVDBID
	}
	if n.IMDbID != "" {
		in["imdbId"] = n.IMDbID
	}
	if n.Year > 0 {
		in["year"] = n.Year
	}
	return in
}

type Added struct {
	ID string
	// Hydrated is false while Scryer is still fetching metadata, so the
	// episode list may not exist yet.
	Hydrated bool
}

func (c *Client) AddSeries(ctx context.Context, n NewSeries) (Added, error) {
	const m = `mutation($input: AddTitleInput!) { addTitle(input: $input) { title { id } metadataHydrationState } }`
	var out struct {
		AddTitle struct {
			Title struct {
				ID string `json:"id"`
			} `json:"title"`
			State string `json:"metadataHydrationState"`
		} `json:"addTitle"`
	}
	if err := c.do(ctx, m, input(n.input()), &out); err != nil {
		return Added{}, err
	}
	return Added{ID: out.AddTitle.Title.ID, Hydrated: out.AddTitle.State != "PENDING"}, nil
}

func (c *Client) SetEpisodesMonitored(ctx context.Context, ids []string, monitored bool) error {
	const m = `mutation($input: SetEpisodesMonitoredInput!) { setEpisodesMonitored(input: $input) { id } }`
	return c.do(ctx, m, input(map[string]any{"episodeIds": ids, "monitored": monitored}), nil)
}

// SetMonitoring changes a title's monitor type and quality profile. An
// empty profile id clears it so the title inherits its library's profile.
func (c *Client) SetMonitoring(ctx context.Context, titleID, monitorType, qualityProfileID string) error {
	options := map[string]any{"monitorType": monitorType, "qualityProfileId": nil}
	if qualityProfileID != "" {
		options["qualityProfileId"] = qualityProfileID
	}
	const m = `mutation($input: UpdateTitleInput!) { updateTitle(input: $input) { id } }`
	return c.do(ctx, m, input(map[string]any{"titleId": titleID, "options": options}), nil)
}

func (c *Client) RemoveTag(ctx context.Context, titleID, tag string) error {
	const m = `mutation($input: UpdateTitleTagsInput!) { updateTitleTags(input: $input) { id } }`
	return c.do(ctx, m, input(map[string]any{"titleIds": []string{titleID}, "remove": []string{tag}}), nil)
}

// Search asks Scryer to look for releases of a title's wanted episodes now.
// ErrSearchBusy means another search is running; Scryer runs one at a time.
var ErrSearchBusy = errors.New("scryer: another search is running")

func (c *Client) Search(ctx context.Context, titleID string) error {
	const m = `mutation($input: TriggerAcquisitionSearchInput!) { triggerAcquisitionSearch(input: $input) { id } }`
	err := c.do(ctx, m, input(map[string]any{"titleId": titleID}), nil)
	// Scryer reports this as a generic VALIDATION_ERROR, so only the message
	// tells it apart.
	if e := (*Error)(nil); errors.As(err, &e) && strings.Contains(strings.Join(e.Messages, " "), "Another search is running") {
		return fmt.Errorf("%w: %v", ErrSearchBusy, err)
	}
	return err
}

// DeleteTitle removes a title and its files. Scryer requires the fingerprint
// of a fresh delete preview, and sometimes a typed confirmation.
func (c *Client) DeleteTitle(ctx context.Context, id string) error {
	const q = `query($id: ID!) { deleteTitlePreview(titleId: $id) { fingerprint requiresTypedConfirmation typedConfirmationPrompt } }`
	var prev struct {
		Preview struct {
			Fingerprint string  `json:"fingerprint"`
			NeedsTyped  bool    `json:"requiresTypedConfirmation"`
			Prompt      *string `json:"typedConfirmationPrompt"`
		} `json:"deleteTitlePreview"`
	}
	if err := c.do(ctx, q, map[string]any{"id": id}, &prev); err != nil {
		return err
	}
	in := map[string]any{"titleId": id, "deleteFilesOnDisk": true, "previewFingerprint": prev.Preview.Fingerprint}
	if prev.Preview.NeedsTyped {
		if prev.Preview.Prompt == nil {
			return fmt.Errorf("scryer: deleting %s needs a typed confirmation but no prompt was given", id)
		}
		in["typedConfirmation"] = *prev.Preview.Prompt
	}
	const m = `mutation($input: DeleteTitleInput!) { deleteTitle(input: $input) { id } }`
	return c.do(ctx, m, input(in), nil)
}

func input(v map[string]any) map[string]any { return map[string]any{"input": v} }
