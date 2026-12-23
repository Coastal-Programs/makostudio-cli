package mako

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"
)

// Page is one page of a list.
type Page[T any] struct {
	Data       []T     `json:"data"`
	NextCursor *string `json:"nextCursor"`
	HasMore    bool    `json:"hasMore"`
}

// AddRest gets every later page and adds it to p.
func (p *Page[T]) AddRest(get func(cursor string) (*Page[T], error)) error {
	for p.HasMore && p.NextCursor != nil {
		next, err := get(*p.NextCursor)
		if err != nil {
			return err
		}
		if next.HasMore && next.NextCursor != nil && *next.NextCursor == *p.NextCursor {
			return errors.New("the server sent the same page twice")
		}
		p.Data = append(p.Data, next.Data...)
		p.HasMore, p.NextCursor = next.HasMore, next.NextCursor
	}
	return nil
}

const (
	promptsPath = "/api/prompts"
	quotesPath  = "/api/quotes"
)

// Prompt is a prompt saved with an example image.
type Prompt struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Prompt    string `json:"prompt"`
	ImageURL  string `json:"imageUrl"`
	CreatedAt string `json:"createdAt"`
}

// Prompts lists saved prompts.
func (c *Client) Prompts(ctx context.Context, q url.Values) (*Page[Raw[Prompt]], error) {
	return call[Page[Raw[Prompt]]](ctx, c, http.MethodGet, promptsPath, q, nil)
}

// CreatePrompt saves a prompt.
func (c *Client) CreatePrompt(ctx context.Context, title, prompt, imageURL string) (*Raw[Prompt], error) {
	body := map[string]string{"title": title, "prompt": prompt, "imageUrl": imageURL}
	return call[Raw[Prompt]](ctx, c, http.MethodPost, promptsPath, nil, body)
}

// RenamePrompt changes a prompt's title. The server also says yes to an ID that
// doesn't exist.
func (c *Client) RenamePrompt(ctx context.Context, id, title string) error {
	return c.changeItem(ctx, http.MethodPatch, promptsPath, id, "", map[string]string{"title": title})
}

// DeletePrompt deletes a prompt for good. The server also says yes to an ID that
// doesn't exist.
func (c *Client) DeletePrompt(ctx context.Context, id string) error {
	return c.changeItem(ctx, http.MethodDelete, promptsPath, id, "", nil)
}

// Improvement is a rewritten prompt and who wrote it: "anthropic" or "chatgpt".
type Improvement struct {
	Prompt   string `json:"prompt"`
	Provider string `json:"provider"`
}

// ImproveInput is a draft prompt and what it is for.
type ImproveInput struct {
	Prompt       string            `json:"prompt"`
	TargetModel  string            `json:"targetModel"`
	Settings     map[string]string `json:"settings,omitempty"`
	CharacterIDs []string          `json:"characterIds,omitempty"`
	ProductIDs   []string          `json:"productIds,omitempty"`
}

// ImprovePrompt rewrites a prompt for one model. It can cost money, so it is only
// sent once. The server alone gives the model a minute.
func (c *Client) ImprovePrompt(ctx context.Context, in ImproveInput) (*Raw[Improvement], error) {
	var out Raw[Improvement]
	r := Request{Method: http.MethodPost, Path: "/api/copilot/improve", Body: in, Timeout: 2 * time.Minute}
	if err := c.Do(ctx, r, &out); err != nil {
		return nil, err
	}
	if out.V.Prompt == "" {
		return nil, errors.New("the server sent no prompt back")
	}
	return &out, nil
}

// Quote is a line for a talking character to say.
type Quote struct {
	ID        string `json:"id"`
	Text      string `json:"text"`
	CreatedAt string `json:"createdAt"`
}

type quoteList struct {
	Data []Raw[Quote] `json:"data"`
}

// Quotes lists saved quotes, newest first. The server leaves out the oldest ones
// of a very long list.
func (c *Client) Quotes(ctx context.Context) ([]Raw[Quote], error) {
	out, err := call[quoteList](ctx, c, http.MethodGet, quotesPath, nil, nil)
	if err != nil {
		return nil, err
	}
	return out.Data, nil
}

// CreateQuotes saves quotes. The server drops repeats.
func (c *Client) CreateQuotes(ctx context.Context, texts []string) ([]Raw[Quote], error) {
	out, err := call[quoteList](ctx, c, http.MethodPost, quotesPath, nil, map[string]any{"texts": texts})
	if err != nil {
		return nil, err
	}
	return out.Data, nil
}

// UpdateQuote changes a quote's text.
func (c *Client) UpdateQuote(ctx context.Context, id, text string) error {
	return c.changeItem(ctx, http.MethodPatch, quotesPath, id, "", map[string]string{"text": text})
}

// DeleteQuote deletes a quote for good. The server also says yes to an ID that
// doesn't exist.
func (c *Client) DeleteQuote(ctx context.Context, id string) error {
	return c.changeItem(ctx, http.MethodDelete, quotesPath, id, "", nil)
}
