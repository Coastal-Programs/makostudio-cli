package mako

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
)

// EntityKind is a character or a product. Both work the same way.
type EntityKind string

// The kinds of entity.
const (
	Character EntityKind = "character"
	Product   EntityKind = "product"
)

func (k EntityKind) path() string { return "/api/" + string(k) + "s" }

// Entity is a saved character or product.
type Entity struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	ReferenceImages []string `json:"referenceImages"`
	SheetState      string   `json:"sheetState"`
	VoiceSampleName *string  `json:"voiceSampleName"`
	CreatedAt       string   `json:"createdAt"`
}

// EntityInput creates or changes an entity. Empty fields are left as they are.
type EntityInput struct {
	Name            string   `json:"name,omitempty"`
	ReferenceImages []string `json:"referenceImages,omitempty"` // replaces the whole list
	ThumbnailURL    string   `json:"thumbnailUrl,omitempty"`
	FaceConsent     bool     `json:"faceConsent,omitempty"` // only when the user said so
}

var uuidOnly = regexp.MustCompile("^" + uuidText + "$")

// itemPath refuses anything but an ID, so a typo can't reach another route.
func itemPath(base, id, rest string) (string, error) {
	if !uuidOnly.MatchString(id) {
		return "", fmt.Errorf("%q isn't an ID. IDs look like 0a1b2c3d-0000-4000-8000-000000000000", Redact(id))
	}
	return base + "/" + id + rest, nil
}

func call[T any](ctx context.Context, c *Client, method, path string, q url.Values, body any) (*T, error) {
	var out T
	if err := c.Do(ctx, Request{Method: method, Path: path, Query: q, Body: body}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// callItem is call for one item, by ID.
func callItem[T any](ctx context.Context, c *Client, method, base, id, rest string, body any) (*T, error) {
	path, err := itemPath(base, id, rest)
	if err != nil {
		return nil, err
	}
	return call[T](ctx, c, method, path, nil, body)
}

func (c *Client) changeItem(ctx context.Context, method, base, id, rest string, body any) error {
	path, err := itemPath(base, id, rest)
	if err != nil {
		return err
	}
	return c.Do(ctx, Request{Method: method, Path: path, Body: body}, nil)
}

// Entities lists every character or product.
func (c *Client) Entities(ctx context.Context, k EntityKind) ([]Raw[Entity], error) {
	out, err := call[[]Raw[Entity]](ctx, c, http.MethodGet, k.path(), nil, nil)
	if err != nil {
		return nil, err
	}
	return *out, nil
}

// Entity reads one character or product.
func (c *Client) Entity(ctx context.Context, k EntityKind, id string) (*Raw[Entity], error) {
	return callItem[Raw[Entity]](ctx, c, http.MethodGet, k.path(), id, "", nil)
}

// CreateEntity saves a new character or product.
func (c *Client) CreateEntity(ctx context.Context, k EntityKind, in EntityInput) (*Raw[Entity], error) {
	return call[Raw[Entity]](ctx, c, http.MethodPost, k.path(), nil, in)
}

// UpdateEntity changes a character or product.
func (c *Client) UpdateEntity(ctx context.Context, k EntityKind, id string, in EntityInput) (*Raw[Entity], error) {
	return callItem[Raw[Entity]](ctx, c, http.MethodPatch, k.path(), id, "", in)
}

// DeleteEntity deletes a character or product for good. The server also says yes
// to an ID that doesn't exist.
func (c *Client) DeleteEntity(ctx context.Context, k EntityKind, id string) error {
	return c.changeItem(ctx, http.MethodDelete, k.path(), id, "", nil)
}

// MadeWith is an image or video that used an entity.
type MadeWith struct {
	Type   string `json:"type"`
	ID     string `json:"id"`
	Prompt string `json:"prompt"`
}

// MadeWith lists the latest images and videos that used an entity.
func (c *Client) MadeWith(ctx context.Context, k EntityKind, id string) ([]Raw[MadeWith], error) {
	type list struct {
		Items []Raw[MadeWith] `json:"items"`
	}
	out, err := callItem[list](ctx, c, http.MethodGet, k.path(), id, "/made-with", nil)
	if err != nil {
		return nil, err
	}
	return out.Items, nil
}

// Sheet is an entity's reference sheet.
type Sheet struct {
	State string  `json:"sheetState"`
	URL   *string `json:"sheetUrl"`
	Spec  *string `json:"sheetSpec"`
}

// ReviewSheet approves a reference sheet, or only saves its details list. A nil
// spec keeps the details as they are.
func (c *Client) ReviewSheet(ctx context.Context, k EntityKind, id string, approve bool, spec *string) (*Raw[Sheet], error) {
	body := struct {
		Action string  `json:"action"`
		Spec   *string `json:"sheetSpec,omitempty"`
	}{"save", spec}
	if approve {
		body.Action = "approve"
	}
	return callItem[Raw[Sheet]](ctx, c, http.MethodPatch, k.path(), id, "/sheet", body)
}

// DeleteSheet removes a reference sheet and its file.
func (c *Client) DeleteSheet(ctx context.Context, k EntityKind, id string) error {
	return c.changeItem(ctx, http.MethodDelete, k.path(), id, "/sheet", nil)
}

// Voice is a character's voice sample.
type Voice struct {
	URL     string `json:"voiceSampleUrl"`
	Name    string `json:"voiceSampleName,omitempty"`
	Consent bool   `json:"voiceConsent"` // only when the user said so
}

// SetVoice sets or replaces a character's voice sample.
func (c *Client) SetVoice(ctx context.Context, id string, v Voice) (*Raw[Voice], error) {
	return callItem[Raw[Voice]](ctx, c, http.MethodPut, Character.path(), id, "/voice", v)
}

// RemoveVoice takes the voice sample off a character.
func (c *Client) RemoveVoice(ctx context.Context, id string) error {
	return c.changeItem(ctx, http.MethodDelete, Character.path(), id, "/voice", nil)
}
