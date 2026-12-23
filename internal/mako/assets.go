package mako

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// Raw is a server object that keeps every field as sent, so new ones show up
// without a CLI update. V holds the fields the CLI reads.
type Raw[T any] struct {
	V   T
	raw json.RawMessage
}

// UnmarshalJSON reads V and keeps the rest.
func (r *Raw[T]) UnmarshalJSON(b []byte) error {
	r.raw = append(json.RawMessage(nil), b...)
	return json.Unmarshal(b, &r.V)
}

// MarshalJSON writes the object as the server sent it.
func (r Raw[T]) MarshalJSON() ([]byte, error) { return r.raw, nil }

// With returns a copy with fields replaced or added, and the rest as sent.
func (r Raw[T]) With(fields map[string]any) (*Raw[T], error) {
	all := map[string]json.RawMessage{}
	if r.raw != nil {
		if err := json.Unmarshal(r.raw, &all); err != nil {
			return nil, fmt.Errorf("reading the answer: %w", err)
		}
	}
	for name, value := range fields {
		b, err := json.Marshal(value)
		if err != nil {
			return nil, fmt.Errorf("encoding %s: %w", name, err)
		}
		all[name] = b
	}
	b, err := json.Marshal(all)
	if err != nil {
		return nil, fmt.Errorf("encoding the answer: %w", err)
	}
	var out Raw[T]
	return &out, json.Unmarshal(b, &out)
}

// Asset is one item in the library.
type Asset struct {
	Key       string  `json:"key"`
	Kind      string  `json:"kind"`
	Source    string  `json:"source"`
	Name      *string `json:"name"`   // uploads and other stored files
	Prompt    string  `json:"prompt"` // made images and videos
	CreatedAt string  `json:"createdAt"`
	DeletedAt string  `json:"deletedAt"` // only in the deleted list
	DaysLeft  *int    `json:"daysLeft"`  // nil when it is kept because something uses it
}

// AssetPage is one page of the library.
type AssetPage struct {
	Page[Raw[Asset]]
	Counts json.RawMessage `json:"counts,omitempty"` // first page only
}

// Assets lists the library.
func (c *Client) Assets(ctx context.Context, q url.Values) (*AssetPage, error) {
	var page AssetPage
	if err := c.Do(ctx, Request{Method: http.MethodGet, Path: "/api/assets", Query: q}, &page); err != nil {
		return nil, err
	}
	return &page, nil
}

// DeletedAssets is everything that can still be restored.
type DeletedAssets struct {
	Data      []Raw[Asset] `json:"data"`
	Truncated bool         `json:"truncated"`
	GraceDays float64      `json:"graceDays"`
}

// DeletedAssets lists Recently deleted.
func (c *Client) DeletedAssets(ctx context.Context) (*DeletedAssets, error) {
	var out DeletedAssets
	if err := c.Do(ctx, Request{Method: http.MethodGet, Path: "/api/assets/deleted"}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Storage is how full the workspace is.
type Storage struct {
	UsedBytes  int64  `json:"usedBytes"`
	LimitBytes int64  `json:"limitBytes"`
	Level      string `json:"level"`
}

// Storage reads the workspace's storage use.
func (c *Client) Storage(ctx context.Context) (*Raw[Storage], error) {
	var out Raw[Storage]
	if err := c.Do(ctx, Request{Method: http.MethodGet, Path: "/api/workspaces/storage"}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// AssetRef points at one library item. Made images and videos have an ID, stored
// files a URL.
type AssetRef struct {
	Type string `json:"type"`
	ID   string `json:"id,omitempty"`
	URL  string `json:"url,omitempty"`
}

var (
	uuidText  = `[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}`
	madeKey   = regexp.MustCompile(`^(image|video):(` + uuidText + `)$`)
	madeURL   = regexp.MustCompile(`^/api/media/(image|video)s/(` + uuidText + `)$`)
	storedURL = regexp.MustCompile(`^/api/files/[A-Za-z0-9_-]+/[A-Za-z0-9_-]+/[A-Za-z0-9_-][A-Za-z0-9._-]*$`)
)

// ParseAssetRef reads a key or url from the asset list.
func ParseAssetRef(s string) (AssetRef, error) {
	s = strings.TrimSpace(s)
	for _, re := range []*regexp.Regexp{madeKey, madeURL} {
		if m := re.FindStringSubmatch(s); m != nil {
			return AssetRef{Type: m[1], ID: m[2]}, nil
		}
	}
	if u := strings.TrimPrefix(s, "file:"); storedURL.MatchString(u) {
		return AssetRef{Type: "file", URL: u}, nil
	}
	return AssetRef{}, inputErrorf("%q isn't an asset. Use a key from: mako assets list", Redact(s))
}

// Key names the item the way the asset list does.
func (r AssetRef) Key() string {
	if r.Type == "file" {
		return "file:" + r.URL
	}
	return r.Type + ":" + r.ID
}

// Path is where the full-size original is served.
func (r AssetRef) Path() string {
	if r.Type == "file" {
		return r.URL
	}
	return "/api/media/" + r.Type + "s/" + r.ID
}

// AssetResult is what happened to one item.
type AssetResult struct {
	Key    string          `json:"key"`
	Status string          `json:"status"`
	UsedBy json.RawMessage `json:"usedBy,omitempty"`
}

const maxAssetsPerCall = 100 // the server refuses more

// DeleteAssets moves items to Recently deleted. Results already in are returned
// with any error.
func (c *Client) DeleteAssets(ctx context.Context, refs []AssetRef) ([]AssetResult, error) {
	return c.changeAssets(ctx, "/api/assets/delete", refs)
}

// RestoreAssets brings items back from Recently deleted.
func (c *Client) RestoreAssets(ctx context.Context, refs []AssetRef) ([]AssetResult, error) {
	return c.changeAssets(ctx, "/api/assets/restore", refs)
}

func (c *Client) changeAssets(ctx context.Context, path string, refs []AssetRef) ([]AssetResult, error) {
	all := []AssetResult{}
	for len(refs) > 0 {
		n := min(len(refs), maxAssetsPerCall)
		var out struct {
			Results []AssetResult `json:"results"`
		}
		body := map[string]any{"items": refs[:n]}
		if err := c.Do(ctx, Request{Method: http.MethodPost, Path: path, Body: body}, &out); err != nil {
			return all, err
		}
		if len(out.Results) == 0 {
			return all, errors.New("the server didn't say what happened to each item. Check with: mako assets list")
		}
		all = append(all, out.Results...)
		refs = refs[n:]
	}
	return all, nil
}
