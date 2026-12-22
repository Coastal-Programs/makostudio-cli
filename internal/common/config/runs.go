package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// Run is a job about to be sent. It is saved first, so a send that got no answer
// can be repeated under the same ID instead of being paid for twice.
type Run struct {
	ID          string          `json:"id"`
	URL         string          `json:"url"`
	WorkspaceID string          `json:"workspaceId"`
	UserID      string          `json:"userId"`
	Kind        string          `json:"kind"`
	Input       json.RawMessage `json:"input"`
	CreatedAt   time.Time       `json:"createdAt"`
}

func runsDir() (string, error) {
	path, err := DefaultPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(path), "runs"), nil
}

func (r Run) path() (string, error) {
	dir, err := runsDir()
	return filepath.Join(dir, r.ID+".json"), err
}

// Save keeps the run until Delete.
func (r Run) Save() error {
	path, err := r.path()
	if err != nil {
		return err
	}
	data, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("encoding the run: %w", err)
	}
	return writePrivate(path, data)
}

// Delete forgets the run.
func (r Run) Delete() error {
	path, err := r.path()
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("forgetting the run: %w", err)
	}
	return nil
}

// Runs lists the runs that never got an answer, oldest first.
func Runs() ([]Run, error) {
	dir, err := runsDir()
	if err != nil {
		return nil, err
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, fmt.Errorf("reading saved runs: %w", err)
	}
	runs := make([]Run, 0, len(files))
	for _, file := range files {
		data, err := os.ReadFile(file) //nolint:gosec // G304: found in our own folder
		if errors.Is(err, os.ErrNotExist) {
			continue // another mako just finished it
		}
		var r Run
		if err == nil {
			err = json.Unmarshal(data, &r)
		}
		if err != nil {
			return nil, fmt.Errorf("reading the saved run %s: %w", file, err)
		}
		runs = append(runs, r)
	}
	slices.SortFunc(runs, func(a, b Run) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return runs, nil
}
