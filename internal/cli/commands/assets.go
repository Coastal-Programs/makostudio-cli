package commands

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/Coastal-Programs/makostudio-cli/internal/mako"
	"github.com/spf13/cobra"
)

// NewAssetsCmd groups the library commands.
func NewAssetsCmd(a *App) *cobra.Command {
	return newGroup("assets", "List, download, upload and delete library files",
		newAssetsListCmd(a), newAssetsDownloadCmd(a), newAssetsUploadCmd(a), newAssetsDeleteCmd(a),
		newAssetsDeletedCmd(a), newAssetsRestoreCmd(a), newAssetsStorageCmd(a))
}

type assetRow struct {
	Key     string `json:"key"`
	Kind    string `json:"kind"`
	Source  string `json:"source"`
	Created string `json:"created"`
	Title   string `json:"title"`
}

func assetRows(items []mako.Raw[mako.Asset]) []assetRow {
	rows := make([]assetRow, len(items))
	for i, item := range items {
		v := item.V
		title := v.Prompt
		if v.Name != nil {
			title = *v.Name
		}
		rows[i] = assetRow{v.Key, v.Kind, v.Source, v.CreatedAt, shorten(title)}
	}
	return rows
}

// oneOf checks a filter here because the server ignores ones it doesn't know,
// which would list everything instead.
func oneOf(flag, value string, allowed ...string) error {
	if value == "" || slices.Contains(allowed, value) {
		return nil
	}
	return usagef("--%s must be one of: %s", flag, strings.Join(allowed, ", "))
}

func newAssetsListCmd(a *App) *cobra.Command {
	var kind, source, sort, search, batch, cursor string
	var limit int
	var all bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List images, videos and files, newest first",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := errors.Join(
				oneOf("kind", kind, "image", "video", "audio"),
				oneOf("source", source, "made", "uploaded"),
				oneOf("sort", sort, "newest", "oldest"),
			); err != nil {
				return err
			}
			if limit < 1 || limit > 100 {
				return usagef("--limit must be from 1 to 100")
			}
			q := url.Values{"limit": {strconv.Itoa(limit)}}
			for name, value := range map[string]string{"kind": kind, "source": source, "sort": sort, "q": search, "batchId": batch, "cursor": cursor} {
				if value != "" {
					q.Set(name, value)
				}
			}
			c, err := a.connect(cmd.Context())
			if err != nil {
				return err
			}
			page, err := c.Assets(cmd.Context(), q)
			if err != nil {
				return err
			}
			if all {
				err = page.AddRest(func(cursor string) (*mako.Page[mako.Raw[mako.Asset]], error) {
					q.Set("cursor", cursor)
					next, nextErr := c.Assets(cmd.Context(), q)
					if nextErr != nil {
						return nil, nextErr
					}
					return &next.Page, nil
				})
				if err != nil {
					return err
				}
			}
			a.noteMore(page.HasMore, page.NextCursor)
			return a.printRows(page, assetRows(page.Data))
		},
	}
	f := cmd.Flags()
	f.StringVar(&kind, "kind", "", "Only image, video or audio")
	f.StringVar(&source, "source", "", "Only made or uploaded")
	f.StringVar(&sort, "sort", "", "newest or oldest first (default newest)")
	f.StringVar(&search, "search", "", "Words in the prompt or file name")
	f.StringVar(&batch, "batch", "", "Only results of one workflow batch, by ID")
	f.IntVar(&limit, "limit", 48, "Items per page, up to 100")
	f.StringVar(&cursor, "cursor", "", "Continue from nextCursor of an earlier page")
	f.BoolVar(&all, "all", false, "Get every page")
	return cmd
}

func parseRefs(args []string) ([]mako.AssetRef, error) {
	refs := make([]mako.AssetRef, 0, len(args))
	for _, arg := range args {
		ref, err := mako.ParseAssetRef(arg)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(refs, ref) {
			refs = append(refs, ref)
		}
	}
	return refs, nil
}

func newAssetsDownloadCmd(a *App) *cobra.Command {
	var dir string
	var force bool
	cmd := &cobra.Command{
		Use:   "download <key>...",
		Short: "Save full-size originals",
		Long:  "Save full-size originals. Keys come from: mako assets list",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			refs, err := parseRefs(args)
			if err != nil {
				return err
			}
			if err = os.MkdirAll(dir, 0o750); err != nil {
				return usagef("creating the folder: %w", err)
			}
			c, err := a.connect(cmd.Context())
			if err != nil {
				return err
			}
			type row struct {
				Key string `json:"key"`
				mako.Saved
			}
			return eachItem(cmd.Context(), a, refs, func(ctx context.Context, ref mako.AssetRef) (row, error) {
				saved, err := c.Download(ctx, ref, dir, force)
				if err != nil {
					return row{}, fmt.Errorf("%s: %w", ref.Key(), err)
				}
				return row{ref.Key(), saved}, nil
			})
		},
	}
	cmd.Flags().StringVar(&dir, "out", ".", "Folder to save in")
	cmd.Flags().BoolVar(&force, "force", false, "Replace files that already exist")
	return cmd
}

func newAssetsUploadCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "upload <file>...",
		Short: "Add image, video or audio files to the library",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			for _, file := range args {
				if err := mako.CheckUpload(file); err != nil {
					return err
				}
			}
			c, err := a.connect(cmd.Context())
			if err != nil {
				return err
			}
			type row struct {
				File string `json:"file"`
				Key  string `json:"key"`
				URL  string `json:"url"`
			}
			return eachItem(cmd.Context(), a, args, func(ctx context.Context, file string) (row, error) {
				u, err := c.Upload(ctx, file)
				if err != nil {
					return row{}, fmt.Errorf("%s: %w", file, lostAnswer(err))
				}
				return row{file, "file:" + u, u}, nil
			})
		},
	}
}

// eachItem stops at the first failure but still prints what was already done, so
// nobody repeats it.
func eachItem[T, R any](ctx context.Context, a *App, items []T, do func(context.Context, T) (R, error)) error {
	rows := make([]R, 0, len(items))
	for _, item := range items {
		row, err := do(ctx, item)
		if err != nil {
			if len(rows) > 0 {
				return errors.Join(a.print(rows), err)
			}
			return err
		}
		rows = append(rows, row)
	}
	return a.print(rows)
}

func newAssetsDeleteCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "delete <key>...",
		Short: "Move items to Recently deleted",
		Long: `Move items to Recently deleted, where they can be restored for a limited time.

Anything still used by a character, product, video, prompt or workflow is kept.
Undo with: mako assets restore <key>`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.changeAssets(cmd.Context(), args, (*mako.Client).DeleteAssets, "deleted", "deleted")
		},
	}
}

func newAssetsRestoreCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "restore <key>...",
		Short: "Bring items back from Recently deleted",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.changeAssets(cmd.Context(), args, (*mako.Client).RestoreAssets, "restored", "restored", "not_deleted")
		},
	}
}

type assetChange func(*mako.Client, context.Context, []mako.AssetRef) ([]mako.AssetResult, error)

// changeAssets prints what happened to each item and fails unless every one ended
// in a done status.
func (a *App) changeAssets(ctx context.Context, args []string, change assetChange, verb string, done ...string) error {
	refs, err := parseRefs(args)
	if err != nil {
		return err
	}
	c, err := a.connect(ctx)
	if err != nil {
		return err
	}
	results, err := change(c, ctx, refs)
	if err != nil && len(results) == 0 {
		return err
	}
	if printErr := a.print(results); printErr != nil || err != nil {
		return errors.Join(printErr, err)
	}
	missed := 0
	for _, r := range results {
		if !slices.Contains(done, r.Status) {
			missed++
		}
	}
	if missed > 0 {
		return fmt.Errorf("%d of %d not %s. See the status of each", missed, len(results), verb)
	}
	return nil
}

func newAssetsDeletedCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "deleted",
		Short: "List what can still be restored",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.connect(cmd.Context())
			if err != nil {
				return err
			}
			out, err := c.DeletedAssets(cmd.Context())
			if err != nil {
				return err
			}
			type row struct {
				assetRow
				Deleted  string `json:"deleted"`
				DaysLeft *int   `json:"daysLeft"`
			}
			rows := make([]row, len(out.Data))
			for i, r := range assetRows(out.Data) {
				rows[i] = row{r, out.Data[i].V.DeletedAt, out.Data[i].V.DaysLeft}
			}
			if out.Truncated && !a.json() {
				a.notef("Only the most recent %d are listed.", len(rows))
			}
			return a.printRows(out, rows)
		},
	}
}

func newAssetsStorageCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "storage",
		Short: "Show how much storage is used",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.connect(cmd.Context())
			if err != nil {
				return err
			}
			s, err := c.Storage(cmd.Context())
			if err != nil {
				return err
			}
			return a.printRows(s, s.V)
		},
	}
}
