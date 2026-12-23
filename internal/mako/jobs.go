package mako

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"time"
)

const jobsPath = "/api/cli/jobs"

// Job states the server uses.
const (
	JobQueued    = "queued"
	JobRunning   = "running"
	JobSucceeded = "succeeded"
	JobFailed    = "failed"
	JobUnknown   = "unknown"
)

// Price is what a job would cost. A nil USD means nobody knows, not that it is free.
type Price struct {
	USD  *float64 `json:"usd"`
	Line string   `json:"line"`
	Note string   `json:"note"`
}

// Job is one paid or free piece of work on the server.
type Job struct {
	ID        string          `json:"id"`
	Kind      string          `json:"kind"`
	Status    string          `json:"status"`
	CreatedAt string          `json:"createdAt"`
	Result    json.RawMessage `json:"result"`
	Error     *struct {
		Message   string `json:"error"`
		Code      string `json:"code"`
		Retryable *bool  `json:"retryable"`
		RequestID string `json:"requestId"`
	} `json:"error"`
}

// Err is why a finished job has no result, or nil.
func (j Job) Err() error {
	if j.Status != JobFailed && j.Status != JobUnknown {
		return nil
	}
	e := &APIError{Message: "the job ended without a result. Check mako assets list before making it again"}
	if j.Error != nil {
		if j.Error.Message != "" {
			e.Message = Redact(j.Error.Message)
		}
		e.Code, e.Retryable, e.RequestID = j.Error.Code, j.Error.Retryable, j.Error.RequestID
	}
	if j.Status == JobUnknown {
		e.Code = "OUTCOME_UNKNOWN"
	}
	return e
}

// Outputs lists the files a job made. The result has a different shape per kind.
func (j Job) Outputs() []AssetRef {
	var r struct {
		ResultURLs []string `json:"resultUrls"`
		VideoURL   string   `json:"videoUrl"`
		AudioURL   string   `json:"audioUrl"`
		SheetURL   string   `json:"sheetUrl"`
		Video      struct {
			URL string `json:"url"`
		} `json:"video"`
	}
	if json.Unmarshal(j.Result, &r) != nil {
		return nil
	}
	var refs []AssetRef
	for _, u := range append(r.ResultURLs, r.VideoURL, r.Video.URL, r.AudioURL, r.SheetURL) {
		if ref, err := ParseAssetRef(u); err == nil && !slices.Contains(refs, ref) {
			refs = append(refs, ref)
		}
	}
	return refs
}

type jobRequest struct {
	Kind  string          `json:"kind"`
	Input json.RawMessage `json:"input"`
}

// Price checks a job's input and says what it would cost. Nothing is run.
func (c *Client) Price(ctx context.Context, kind string, input json.RawMessage) (*Price, error) {
	var out Price
	r := Request{Method: http.MethodPost, Path: "/api/cli/quote", Body: jobRequest{kind, input}}
	if err := c.Do(ctx, r, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Submit starts a job. The same key and input always give the same job, so it is
// safe to send again.
func (c *Client) Submit(ctx context.Context, kind string, input json.RawMessage, key string) (*Raw[Job], error) {
	var out Raw[Job]
	r := Request{Method: http.MethodPost, Path: jobsPath, Body: jobRequest{kind, input}, IdempotencyKey: key}
	if err := c.Do(ctx, r, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Job reads one job.
func (c *Client) Job(ctx context.Context, id string) (*Raw[Job], error) {
	return callItem[Raw[Job]](ctx, c, http.MethodGet, jobsPath, id, "", nil)
}

// Jobs lists your jobs, newest first.
func (c *Client) Jobs(ctx context.Context, q url.Values) (*Page[Raw[Job]], error) {
	return call[Page[Raw[Job]]](ctx, c, http.MethodGet, jobsPath, q, nil)
}

// LastFrame saves the last frame of a video as an image and returns its URL.
func (c *Client) LastFrame(ctx context.Context, videoID string) (string, error) {
	path, err := itemPath("/api/videos", videoID, "/last-frame")
	if err != nil {
		return "", err
	}
	var out struct {
		URL string `json:"url"`
	}
	err = c.Do(ctx, Request{Method: http.MethodPost, Path: path, Timeout: 5 * time.Minute}, &out)
	return out.URL, err
}
