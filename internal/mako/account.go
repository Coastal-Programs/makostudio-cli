package mako

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// Me describes the token in use and what it can reach.
type Me struct {
	APIVersion int `json:"apiVersion"`
	User       struct {
		ID    string `json:"id"`
		Email string `json:"email"`
		Name  string `json:"name"`
	} `json:"user"`
	Workspace struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"workspace"`
	Role  string `json:"role"`
	Token struct {
		ID        string     `json:"id"`
		Name      string     `json:"name"`
		Scopes    []string   `json:"scopes"`
		ExpiresAt *time.Time `json:"expiresAt"`
	} `json:"token"`
	Access struct {
		CanCreate     bool    `json:"canCreate"`
		Status        string  `json:"status"`
		Reason        string  `json:"reason"`
		Message       string  `json:"message"`
		TrialEndsAt   *string `json:"trialEndsAt"`
		TrialDaysLeft *int    `json:"trialDaysLeft"`
	} `json:"access"`
	Connections struct {
		Fal       bool `json:"fal"`
		Anthropic bool `json:"anthropic"`
		ChatGPT   bool `json:"chatgpt"`
	} `json:"connections"`
}

const mePath = "/api/cli/me"

// Me checks the token and that this client and the server speak the same version.
func (c *Client) Me(ctx context.Context) (*Me, error) {
	var me Me
	if err := c.Do(ctx, Request{Method: http.MethodGet, Path: mePath}, &me); err != nil {
		var ae *APIError
		if errors.As(err, &ae) && ae.Status == http.StatusNotFound {
			return nil, errors.New("this Mako Studio doesn't support the mako command yet")
		}
		return nil, err
	}
	switch {
	case me.APIVersion > APIVersion:
		return nil, errors.New("Mako Studio has moved on. Update the mako command") //nolint:staticcheck,revive // product name
	case me.APIVersion != APIVersion || me.Workspace.ID == "":
		return nil, errors.New("this address didn't answer like Mako Studio. Check the web address")
	}
	return &me, nil
}

// RevokeToken ends the token making the call.
func (c *Client) RevokeToken(ctx context.Context) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: mePath}, nil)
}

// Model is one entry from the server's model list. Every field the server sends
// is kept, so new ones show up without a CLI update.
type Model struct {
	Kind string
	ID   string
	Name string
	// Legacy models still work but are no longer offered in the app.
	Legacy bool
	Priced bool // the server lists a price

	Defaults           map[string]any // the settings the app starts with
	Modes              []string       // video only
	MaxReferenceImages int
	EndFrame           bool // video only: uses an end frame
	EndFrameAlone      bool // video only: even without a start frame
	raw                json.RawMessage
}

// UnmarshalJSON reads the fields the CLI uses and keeps the rest as sent.
func (m *Model) UnmarshalJSON(b []byte) error {
	var known struct {
		Kind string `json:"kind"`
		ID   string `json:"id"`
		Name string `json:"name"`

		Legacy bool `json:"legacy"`
		Price  any  `json:"price"`

		Defaults           map[string]any `json:"defaults"`
		Modes              []string       `json:"modes"`
		MaxReferenceImages int            `json:"maxReferenceImages"`
		EndFrame           bool           `json:"supportsEndFrame"`
		EndFrameAlone      bool           `json:"endFrameAlone"`
	}
	if err := json.Unmarshal(b, &known); err != nil {
		return err
	}
	if known.ID == "" || known.Kind == "" {
		return errors.New("a model has no id or kind")
	}
	*m = Model{Kind: known.Kind, ID: known.ID, Name: known.Name, Legacy: known.Legacy, Priced: known.Price != nil,
		Defaults: known.Defaults, Modes: known.Modes, MaxReferenceImages: known.MaxReferenceImages,
		EndFrame: known.EndFrame, EndFrameAlone: known.EndFrameAlone,
		raw: append(json.RawMessage(nil), b...)}
	return nil
}

// MarshalJSON writes the model as the server sent it.
func (m Model) MarshalJSON() ([]byte, error) { return m.raw, nil }

// Models lists every model the server offers.
func (c *Client) Models(ctx context.Context) ([]Model, error) {
	var out struct {
		Models *[]Model `json:"models"`
	}
	if err := c.Do(ctx, Request{Method: http.MethodGet, Path: "/api/cli/models"}, &out); err != nil {
		return nil, err
	}
	if out.Models == nil {
		return nil, fmt.Errorf("the server's answer has no model list. Update the mako command")
	}
	return *out.Models, nil
}
