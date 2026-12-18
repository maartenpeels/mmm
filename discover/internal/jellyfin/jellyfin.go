// Package jellyfin is a client for the parts of the Jellyfin API that
// Discover uses: users, watch state and collections.
package jellyfin

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/maartenpeels/mmm/discover/internal/httpjson"
)

const pageSize = 1000

type Client struct {
	URL    string
	APIKey string
	HTTP   *http.Client
}

func (c *Client) call(ctx context.Context, method, path string, q url.Values, out any) error {
	u := strings.TrimRight(c.URL, "/") + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	header := http.Header{"Authorization": {fmt.Sprintf(`MediaBrowser Client="discover", Token="%s"`, c.APIKey)}}
	if err := httpjson.Do(ctx, c.HTTP, method, u, header, nil, out); err != nil {
		return fmt.Errorf("jellyfin: %w", err)
	}
	return nil
}

type User struct {
	ID   string `json:"Id"`
	Name string `json:"Name"`
}

func (c *Client) Users(ctx context.Context) ([]User, error) {
	var out []User
	return out, c.call(ctx, http.MethodGet, "/Users", nil, &out)
}

type UserData struct {
	Played         bool       `json:"Played"`
	IsFavorite     bool       `json:"IsFavorite"`
	LastPlayedDate *time.Time `json:"LastPlayedDate"`
}

type Item struct {
	ID                string            `json:"Id"`
	Name              string            `json:"Name"`
	SeriesID          string            `json:"SeriesId"`
	ParentIndexNumber *int              `json:"ParentIndexNumber"`
	ProviderIDs       map[string]string `json:"ProviderIds"`
	UserData          UserData          `json:"UserData"`
}

// ProviderID looks up a provider id by name, ignoring case.
func (i Item) ProviderID(name string) string {
	for k, v := range i.ProviderIDs {
		if strings.EqualFold(k, name) {
			return v
		}
	}
	return ""
}

func (c *Client) items(ctx context.Context, q url.Values) ([]Item, error) {
	var all []Item
	for start := 0; ; start += pageSize {
		q.Set("StartIndex", strconv.Itoa(start))
		q.Set("Limit", strconv.Itoa(pageSize))
		var out struct {
			Items            []Item `json:"Items"`
			TotalRecordCount int    `json:"TotalRecordCount"`
		}
		if err := c.call(ctx, http.MethodGet, "/Items", q, &out); err != nil {
			return nil, err
		}
		all = append(all, out.Items...)
		if len(out.Items) < pageSize || len(all) >= out.TotalRecordCount {
			return all, nil
		}
	}
}

func userItems(userID, itemType string) url.Values {
	return url.Values{
		"userId":           {userID},
		"IncludeItemTypes": {itemType},
		"Recursive":        {"true"},
		"Fields":           {"ProviderIds"},
		"EnableUserData":   {"true"},
		"EnableImages":     {"false"},
	}
}

// Series returns every series with the user's favorite state.
func (c *Client) Series(ctx context.Context, userID string) ([]Item, error) {
	return c.items(ctx, userItems(userID, "Series"))
}

// Episodes returns every episode with the user's played state.
func (c *Client) Episodes(ctx context.Context, userID string) ([]Item, error) {
	return c.items(ctx, userItems(userID, "Episode"))
}

// Collection finds a collection by exact name and returns its id and item
// ids; the id is empty when there is no such collection.
func (c *Client) Collection(ctx context.Context, name string) (string, []string, error) {
	found, err := c.items(ctx, url.Values{"IncludeItemTypes": {"BoxSet"}, "Recursive": {"true"}, "SearchTerm": {name}})
	if err != nil {
		return "", nil, err
	}
	for _, col := range found {
		if col.Name != name {
			continue
		}
		children, err := c.items(ctx, url.Values{"ParentId": {col.ID}})
		if err != nil {
			return "", nil, err
		}
		ids := make([]string, len(children))
		for i, ch := range children {
			ids[i] = ch.ID
		}
		return col.ID, ids, nil
	}
	return "", nil, nil
}

func (c *Client) CreateCollection(ctx context.Context, name string, itemIDs []string) error {
	return c.call(ctx, http.MethodPost, "/Collections", url.Values{"Name": {name}, "Ids": {strings.Join(itemIDs, ",")}}, nil)
}

func (c *Client) AddToCollection(ctx context.Context, collectionID string, itemIDs []string) error {
	return c.call(ctx, http.MethodPost, "/Collections/"+url.PathEscape(collectionID)+"/Items", url.Values{"Ids": {strings.Join(itemIDs, ",")}}, nil)
}

func (c *Client) RemoveFromCollection(ctx context.Context, collectionID string, itemIDs []string) error {
	return c.call(ctx, http.MethodDelete, "/Collections/"+url.PathEscape(collectionID)+"/Items", url.Values{"Ids": {strings.Join(itemIDs, ",")}}, nil)
}

// ServerInfo returns the server's name and version.
func (c *Client) ServerInfo(ctx context.Context) (string, error) {
	var out struct {
		ServerName string `json:"ServerName"`
		Version    string `json:"Version"`
	}
	if err := c.call(ctx, http.MethodGet, "/System/Info", nil, &out); err != nil {
		return "", err
	}
	return out.ServerName + " " + out.Version, nil
}
