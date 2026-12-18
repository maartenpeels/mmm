package main

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Scryer talks to Scryer's GraphQL API. Field names follow the 0.23.3 schema.
type Scryer struct {
	url, key string
}

type gqlError struct {
	Message    string `json:"message"`
	Extensions struct {
		Code string `json:"code"`
	} `json:"extensions"`
}

func (s *Scryer) do(ctx context.Context, query string, vars map[string]any, out any) error {
	var resp struct {
		Data   any        `json:"data"`
		Errors []gqlError `json:"errors"`
	}
	resp.Data = out
	headers := map[string]string{"Authorization": "Bearer " + s.key}
	if err := doJSON(ctx, "POST", s.url+"/graphql", headers, map[string]any{"query": query, "variables": vars}, &resp); err != nil {
		return fmt.Errorf("scryer: %w", err)
	}
	if len(resp.Errors) > 0 {
		var msgs []string
		for _, e := range resp.Errors {
			if e.Extensions.Code != "" {
				msgs = append(msgs, e.Extensions.Code+": "+e.Message)
			} else {
				msgs = append(msgs, e.Message)
			}
		}
		return fmt.Errorf("scryer: %s", strings.Join(msgs, "; "))
	}
	return nil
}

type ExternalID struct {
	Source string `json:"source"`
	Kind   string `json:"kind"`
	Value  string `json:"value"`
}

type ScryerEpisode struct {
	ID            string `json:"id"`
	EpisodeType   string `json:"episodeType"`
	EpisodeNumber string `json:"episodeNumber"`
	SizeBytes     *int64 `json:"sizeBytes"`
}

type ScryerCollection struct {
	ID              string          `json:"id"`
	CollectionType  string          `json:"collectionType"`
	CollectionIndex string          `json:"collectionIndex"`
	Episodes        []ScryerEpisode `json:"episodes"`
}

type ScryerTitle struct {
	ID                string             `json:"id"`
	Name              string             `json:"name"`
	Tags              []string           `json:"tags"`
	ExternalIDs       []ExternalID       `json:"externalIds"`
	SizeBytes         *int64             `json:"sizeBytes"`
	EpisodesOwned     *int               `json:"episodesOwned"`
	EpisodesMonitored *int               `json:"episodesMonitored"`
	Collections       []ScryerCollection `json:"collections"`
}

func (t ScryerTitle) HasTag(tag string) bool {
	for _, x := range t.Tags {
		if strings.EqualFold(x, tag) {
			return true
		}
	}
	return false
}

// ExternalID returns the id from a source whose name contains want (e.g.
// "tmdb"), since Scryer's source naming isn't documented.
func (t ScryerTitle) ExternalID(want string) string {
	for _, e := range t.ExternalIDs {
		if strings.Contains(strings.ToLower(e.Source), want) {
			return e.Value
		}
	}
	return ""
}

func (t ScryerTitle) Bytes() int64 {
	if t.SizeBytes == nil {
		return 0
	}
	return *t.SizeBytes
}

// SeasonEpisodes returns the standard episodes of season n in episode order.
func (t ScryerTitle) SeasonEpisodes(n int) []ScryerEpisode {
	var eps []ScryerEpisode
	for _, c := range t.Collections {
		if c.CollectionType != "SEASON" || c.CollectionIndex != strconv.Itoa(n) {
			continue
		}
		for _, e := range c.Episodes {
			if e.EpisodeType == "STANDARD" {
				eps = append(eps, e)
			}
		}
	}
	sort.SliceStable(eps, func(i, j int) bool { return epNum(eps[i]) < epNum(eps[j]) })
	return eps
}

func (t ScryerTitle) AllEpisodeIDs() []string {
	var ids []string
	for _, c := range t.Collections {
		if c.CollectionType != "SEASON" {
			continue
		}
		for _, e := range c.Episodes {
			ids = append(ids, e.ID)
		}
	}
	return ids
}

func epNum(e ScryerEpisode) float64 {
	f, err := strconv.ParseFloat(e.EpisodeNumber, 64)
	if err != nil {
		return 1e9
	}
	return f
}

const titleListFields = `id name tags externalIds { source kind value } sizeBytes episodesOwned episodesMonitored`

// Titles lists every title, or only those carrying tag when it is non-empty.
func (s *Scryer) Titles(ctx context.Context, tag string) ([]ScryerTitle, error) {
	var all []ScryerTitle
	for offset := 0; ; {
		vars := map[string]any{"limit": 1000, "offset": offset}
		if tag != "" {
			vars["filter"] = map[string]any{"tags": []string{tag}}
		}
		var out struct {
			Titles struct {
				Items   []ScryerTitle `json:"items"`
				HasMore bool          `json:"hasMore"`
			} `json:"titles"`
		}
		err := s.do(ctx, `query($filter: TitleCatalogFilterInput, $limit: Int, $offset: Int) {
			titles(filter: $filter, limit: $limit, offset: $offset) { items { `+titleListFields+` } hasMore }
		}`, vars, &out)
		if err != nil {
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
func (s *Scryer) Title(ctx context.Context, id string) (*ScryerTitle, error) {
	var out struct {
		Title *ScryerTitle `json:"title"`
	}
	err := s.do(ctx, `query($id: ID!) { title(id: $id) { `+titleListFields+`
		collections { id collectionType collectionIndex episodes { id episodeType episodeNumber sizeBytes } } } }`,
		map[string]any{"id": id}, &out)
	return out.Title, err
}

func (s *Scryer) QualityProfiles(ctx context.Context) (map[string]string, error) {
	var out struct {
		QualityProfileSettings struct {
			Profiles []struct{ ID, Name string } `json:"profiles"`
		} `json:"qualityProfileSettings"`
	}
	if err := s.do(ctx, `{ qualityProfileSettings { profiles { id name } } }`, nil, &out); err != nil {
		return nil, err
	}
	m := map[string]string{}
	for _, p := range out.QualityProfileSettings.Profiles {
		m[p.Name] = p.ID
	}
	return m, nil
}

func (s *Scryer) TagDefined(ctx context.Context, label string) (bool, error) {
	var out struct {
		TitleTagDefinitions []struct{ Label string } `json:"titleTagDefinitions"`
	}
	if err := s.do(ctx, `{ titleTagDefinitions { label } }`, nil, &out); err != nil {
		return false, err
	}
	for _, d := range out.TitleTagDefinitions {
		if strings.EqualFold(d.Label, label) {
			return true, nil
		}
	}
	return false, nil
}

func (s *Scryer) CreateTag(ctx context.Context, label, description string) error {
	return s.do(ctx, `mutation($input: CreateTitleTagDefinitionInput!) {
		createTitleTagDefinition(input: $input) { definition { id } } }`,
		map[string]any{"input": map[string]any{"label": label, "description": description}}, &struct{}{})
}

type AddedTitle struct {
	ID        string
	Hydration string
}

func (s *Scryer) AddTitle(ctx context.Context, input map[string]any) (AddedTitle, error) {
	var out struct {
		AddTitle struct {
			Title                  struct{ ID string } `json:"title"`
			MetadataHydrationState string              `json:"metadataHydrationState"`
		} `json:"addTitle"`
	}
	err := s.do(ctx, `mutation($input: AddTitleInput!) {
		addTitle(input: $input) { title { id } metadataHydrationState } }`,
		map[string]any{"input": input}, &out)
	return AddedTitle{ID: out.AddTitle.Title.ID, Hydration: out.AddTitle.MetadataHydrationState}, err
}

func (s *Scryer) SetEpisodesMonitored(ctx context.Context, ids []string, monitored bool) error {
	return s.do(ctx, `mutation($input: SetEpisodesMonitoredInput!) { setEpisodesMonitored(input: $input) { id } }`,
		map[string]any{"input": map[string]any{"episodeIds": ids, "monitored": monitored}}, &struct{}{})
}

// UpdateOptions patches title options. A nil value in options is sent as an
// explicit null, which Scryer treats as "clear and inherit".
func (s *Scryer) UpdateOptions(ctx context.Context, id string, options map[string]any) error {
	return s.do(ctx, `mutation($input: UpdateTitleInput!) { updateTitle(input: $input) { id } }`,
		map[string]any{"input": map[string]any{"titleId": id, "options": options}}, &struct{}{})
}

func (s *Scryer) UpdateTags(ctx context.Context, id string, add, remove []string) error {
	input := map[string]any{"titleIds": []string{id}}
	if len(add) > 0 {
		input["add"] = add
	}
	if len(remove) > 0 {
		input["remove"] = remove
	}
	return s.do(ctx, `mutation($input: UpdateTitleTagsInput!) { updateTitleTags(input: $input) { id } }`,
		map[string]any{"input": input}, &struct{}{})
}

func (s *Scryer) Search(ctx context.Context, titleID string) error {
	return s.do(ctx, `mutation($input: TriggerAcquisitionSearchInput!) { triggerAcquisitionSearch(input: $input) { id } }`,
		map[string]any{"input": map[string]any{"titleId": titleID}}, &struct{}{})
}

// DeleteTitle removes a title and its files, going through Scryer's preview
// step because the delete mutation requires the preview's fingerprint.
func (s *Scryer) DeleteTitle(ctx context.Context, id string) error {
	var prev struct {
		DeleteTitlePreview struct {
			Fingerprint               string  `json:"fingerprint"`
			RequiresTypedConfirmation bool    `json:"requiresTypedConfirmation"`
			TypedConfirmationPrompt   *string `json:"typedConfirmationPrompt"`
		} `json:"deleteTitlePreview"`
	}
	err := s.do(ctx, `query($id: ID!) { deleteTitlePreview(titleId: $id) {
		fingerprint requiresTypedConfirmation typedConfirmationPrompt } }`, map[string]any{"id": id}, &prev)
	if err != nil {
		return err
	}
	p := prev.DeleteTitlePreview
	input := map[string]any{"titleId": id, "deleteFilesOnDisk": true, "previewFingerprint": p.Fingerprint}
	if p.RequiresTypedConfirmation {
		if p.TypedConfirmationPrompt == nil {
			return fmt.Errorf("scryer: delete of %s needs a typed confirmation but gave no prompt", id)
		}
		input["typedConfirmation"] = *p.TypedConfirmationPrompt
	}
	return s.do(ctx, `mutation($input: DeleteTitleInput!) { deleteTitle(input: $input) { id } }`,
		map[string]any{"input": input}, &struct{}{})
}
