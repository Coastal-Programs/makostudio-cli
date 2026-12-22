package mako

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"time"
)

const workflowsPath = "/api/workflows"

// WorkflowItem is a workflow in the list.
type WorkflowItem struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	StepCount int    `json:"stepCount"`
	UpdatedAt string `json:"updatedAt"`
}

// Workflow is a saved workflow with its steps.
type Workflow struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Nodes     []json.RawMessage `json:"nodes"`
	Edges     []json.RawMessage `json:"edges"`
	AppConfig json.RawMessage   `json:"appConfig"`
	UpdatedAt string            `json:"updatedAt"`
}

// WorkflowInput creates or changes a workflow. Empty fields are left as they are.
type WorkflowInput struct {
	Name      string          `json:"name,omitempty"`
	Nodes     json.RawMessage `json:"nodes,omitempty"`
	Edges     json.RawMessage `json:"edges,omitempty"`
	AppConfig json.RawMessage `json:"appConfig,omitempty"` // only when creating
}

// Workflows lists saved workflows.
func (c *Client) Workflows(ctx context.Context) ([]Raw[WorkflowItem], error) {
	out, err := call[[]Raw[WorkflowItem]](ctx, c, http.MethodGet, workflowsPath, nil, nil)
	if err != nil {
		return nil, err
	}
	return *out, nil
}

// Workflow reads one workflow.
func (c *Client) Workflow(ctx context.Context, id string) (*Raw[Workflow], error) {
	return callItem[Raw[Workflow]](ctx, c, http.MethodGet, workflowsPath, id, "", nil)
}

// CreateWorkflow saves a new workflow.
func (c *Client) CreateWorkflow(ctx context.Context, in WorkflowInput) (*Raw[Workflow], error) {
	return call[Raw[Workflow]](ctx, c, http.MethodPost, workflowsPath, nil, in)
}

// UpdateWorkflow changes a workflow.
func (c *Client) UpdateWorkflow(ctx context.Context, id string, in WorkflowInput) (*Raw[Workflow], error) {
	return callItem[Raw[Workflow]](ctx, c, http.MethodPatch, workflowsPath, id, "", in)
}

// DeleteWorkflow deletes a workflow for good.
func (c *Client) DeleteWorkflow(ctx context.Context, id string) error {
	return c.changeItem(ctx, http.MethodDelete, workflowsPath, id, "", nil)
}

// BatchInput chooses what a workflow run makes. Quote and start must send the same.
type BatchInput struct {
	Nonce        string `json:"nonce"` // a new UUID per run; repeating one gives the same batch
	Draft        bool   `json:"draft"`
	Mode         string `json:"mode"`                   // all or pending
	Confirmation string `json:"confirmation,omitempty"` // from the quote
	Confirmed    bool   `json:"confirmed,omitempty"`    // the user agreed to the price
}

// BatchPrice is what a workflow run would cost.
type BatchPrice struct {
	Cents        int    `json:"cents"`
	Pending      int    `json:"pending"`
	Reused       int    `json:"reused"`
	Provider     string `json:"provider"`
	Confirmation string `json:"confirmation"`
}

// Batch states the CLI acts on.
const (
	BatchRunning = "running"
	BatchDone    = "done"
	StepStarted  = "started"
	StepDone     = "done"
)

// Batch is one run of a workflow. The caller sends its steps one by one.
type Batch struct {
	ID     string               `json:"id"`
	Status string               `json:"status"`
	Tasks  []BatchTask          `json:"tasks"`
	Steps  map[string]BatchStep `json:"steps"`
}

// BatchTask is a step to send once everything in Deps is done.
type BatchTask struct {
	ID     string   `json:"id"`
	Deps   []string `json:"deps"`
	Row    int      `json:"row"` // -1 when every variant shares it
	NodeID string   `json:"nodeId"`
}

// BatchStep is how a sent step went.
type BatchStep struct {
	Status  string          `json:"status"`
	Error   string          `json:"error"`
	Unknown bool            `json:"unknown"`
	Updates json.RawMessage `json:"updates"`
}

// Outputs lists the files a step made.
func (s BatchStep) Outputs() []AssetRef {
	var u map[string]any
	if s.Status != StepDone || json.Unmarshal(s.Updates, &u) != nil {
		return nil
	}
	var refs []AssetRef
	for _, name := range []string{"imageUrl", "videoUrl", "audioUrl"} {
		text, _ := u[name].(string)
		if ref, err := ParseAssetRef(text); err == nil && !slices.Contains(refs, ref) {
			refs = append(refs, ref)
		}
	}
	return refs
}

// PriceBatch says what a run would cost. Nothing is started.
func (c *Client) PriceBatch(ctx context.Context, workflowID string, in BatchInput) (*Raw[BatchPrice], error) {
	return callItem[Raw[BatchPrice]](ctx, c, http.MethodPost, workflowsPath, workflowID, "/batches/quote", in)
}

// StartBatch saves a run at the price that was agreed to. No step is sent yet, so
// nothing is paid for.
func (c *Client) StartBatch(ctx context.Context, workflowID string, in BatchInput) (*Raw[Batch], error) {
	return callItem[Raw[Batch]](ctx, c, http.MethodPost, workflowsPath, workflowID, "/batches", in)
}

// Batch reads a run, or the latest one when batchID is empty. It is nil when the
// workflow has never run.
func (c *Client) Batch(ctx context.Context, workflowID, batchID string) (*Raw[Batch], error) {
	rest := "/batches"
	if batchID != "" {
		var err error
		if rest, err = itemPath(rest, batchID, ""); err != nil {
			return nil, err
		}
	}
	out, err := callItem[*Raw[Batch]](ctx, c, http.MethodGet, workflowsPath, workflowID, rest, nil)
	if err != nil {
		return nil, err
	}
	return *out, nil
}

// SendStep pays for and makes one step, and answers when it is finished. It is
// never repeated, except when the server turned it away for being too soon.
func (c *Client) SendStep(ctx context.Context, workflowID, batchID, stepID string) (*Raw[Batch], error) {
	rest, err := itemPath("/batches", batchID, "/steps/"+url.PathEscape(stepID))
	if err != nil {
		return nil, err
	}
	path, err := itemPath(workflowsPath, workflowID, rest)
	if err != nil {
		return nil, err
	}
	var out Raw[Batch]
	// A step can take six minutes. Giving up first would hide how it went.
	if err := c.Do(ctx, Request{Method: http.MethodPost, Path: path, Timeout: 11 * time.Minute}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// StopBatch keeps any more steps of a run from being sent.
func (c *Client) StopBatch(ctx context.Context, workflowID, batchID string) (*Raw[Batch], error) {
	rest, err := itemPath("/batches", batchID, "")
	if err != nil {
		return nil, err
	}
	return callItem[Raw[Batch]](ctx, c, http.MethodDelete, workflowsPath, workflowID, rest, nil)
}
