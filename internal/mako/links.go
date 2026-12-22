package mako

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

// LinkPreview is what a product page offers. The server also sends thumbnails as
// long data URIs, which are left out here.
type LinkPreview struct {
	SourceURL   string          `json:"sourceUrl"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Brand       *string         `json:"brand"`
	Price       json.RawMessage `json:"price"`
	Photos      []LinkPhoto     `json:"photos"`
	Logo        *LinkLogo       `json:"logo"`
	Colours     []string        `json:"colours"`
}

// LinkPhoto is a photo on a product page.
type LinkPhoto struct {
	URL    string `json:"url"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// LinkLogo is the logo on a product page.
type LinkLogo struct {
	URL string `json:"url"`
}

// PreviewLink reads a product page and saves nothing.
func (c *Client) PreviewLink(ctx context.Context, link string) (*LinkPreview, error) {
	return call[LinkPreview](ctx, c, http.MethodPost, "/api/product-links/preview", nil, map[string]string{"url": link})
}

// LinkImport is a product to save from a page.
type LinkImport struct {
	URL             string   `json:"url"`
	Name            string   `json:"name"`
	Description     string   `json:"description,omitempty"`
	PhotoURLs       []string `json:"photoUrls"`
	LogoURL         string   `json:"logoUrl,omitempty"`
	Brand           string   `json:"brand,omitempty"`
	Colours         []string `json:"colours,omitempty"`
	RightsConfirmed bool     `json:"rightsConfirmed"` // only when the user said so
	MakeWorkflow    bool     `json:"makeWorkflow"`    // writes ad wording with a paid text model
}

// LinkImported is the saved product.
type LinkImported struct {
	ProductID    string   `json:"productId"`
	WorkflowID   *string  `json:"workflowId"`
	FailedPhotos []string `json:"failedPhotos"`
	Copy         *string  `json:"copy"`
}

// ImportLink saves a product from a page.
func (c *Client) ImportLink(ctx context.Context, in LinkImport) (*LinkImported, error) {
	var out LinkImported
	// The server may take a minute, and giving up first would hide whether it saved.
	r := Request{Method: http.MethodPost, Path: "/api/product-links/import", Body: in, Timeout: 90 * time.Second}
	if err := c.Do(ctx, r, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
