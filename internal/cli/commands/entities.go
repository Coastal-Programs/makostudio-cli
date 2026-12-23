package commands

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Coastal-Programs/makostudio-cli/internal/mako"
	"github.com/spf13/cobra"
)

const (
	faceFlag      = "confirm-face-rights"
	faceStatement = "you have permission to use these photos"
	// The app stops at this many. The API doesn't check, so extra photos would break
	// the app's own limit.
	maxPhotos = 14
)

// NewCharactersCmd groups the character commands.
func NewCharactersCmd(a *App) *cobra.Command {
	return newGroup("characters", "Manage characters, their reference sheets and voices",
		append(entityCmds(a, mako.Character), newVoiceCmd(a))...)
}

// NewProductsCmd groups the product commands.
func NewProductsCmd(a *App) *cobra.Command {
	return newGroup("products", "Manage products, their reference sheets and imports from a link",
		append(entityCmds(a, mako.Product), newLinkPreviewCmd(a), newLinkImportCmd(a))...)
}

func entityCmds(a *App, k mako.EntityKind) []*cobra.Command {
	return []*cobra.Command{
		newEntityListCmd(a, k), newEntityGetCmd(a, k), newEntityCreateCmd(a, k), newEntityUpdateCmd(a, k),
		newEntityDeleteCmd(a, k), newMadeWithCmd(a, k), newSheetCmd(a, k),
	}
}

type entityRow struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Photos  int    `json:"photos"`
	Sheet   string `json:"sheet"`
	Voice   string `json:"voice,omitempty"`
	Created string `json:"created"`
}

func newEntityRow(e mako.Entity) entityRow {
	row := entityRow{ID: e.ID, Name: e.Name, Photos: len(e.ReferenceImages), Sheet: e.SheetState, Created: e.CreatedAt}
	if e.VoiceSampleName != nil {
		row.Voice = *e.VoiceSampleName
	}
	return row
}

func (a *App) printEntity(e *mako.Raw[mako.Entity]) error { return a.printRows(e, newEntityRow(e.V)) }

func newEntityListCmd(a *App, k mako.EntityKind) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: fmt.Sprintf("List %ss, newest first", k),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.connect(cmd.Context())
			if err != nil {
				return err
			}
			list, err := c.Entities(cmd.Context(), k)
			if err != nil {
				return err
			}
			rows := make([]entityRow, len(list))
			for i, e := range list {
				rows[i] = newEntityRow(e.V)
			}
			return a.printRows(list, rows)
		},
	}
}

func newEntityGetCmd(a *App, k mako.EntityKind) *cobra.Command {
	return &cobra.Command{
		Use:   "get <id>",
		Short: fmt.Sprintf("Show one %s, with its photos", k),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.connect(cmd.Context())
			if err != nil {
				return err
			}
			e, err := c.Entity(cmd.Context(), k, args[0])
			if err != nil {
				return err
			}
			return a.printEntity(e)
		},
	}
}

func faceConsentFlag(cmd *cobra.Command, k mako.EntityKind, consent *bool) {
	if k == mako.Character {
		cmd.Flags().BoolVar(consent, faceFlag, false, "Say that "+faceStatement)
	}
}

func newEntityCreateCmd(a *App, k mako.EntityKind) *cobra.Command {
	var name string
	var photos []string
	var consent bool
	cmd := &cobra.Command{
		Use:   "create",
		Short: fmt.Sprintf("Save a new %s from photos", k),
		Long: fmt.Sprintf(`Save a new %s from photos. The first photo is the cover.

A photo is a file on this computer, which is uploaded first, or a key from: mako assets list`, k),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(name) == "" {
				return usagef("--name can't be empty")
			}
			if len(photos) > maxPhotos {
				return usagef("a %s keeps up to %d photos", k, maxPhotos)
			}
			if k == mako.Character {
				if err := needConsent(consent, faceFlag, faceStatement); err != nil {
					return err
				}
			}
			items, err := parseMedia("image", photos...)
			if err != nil {
				return err
			}
			c, err := a.connect(cmd.Context())
			if err != nil {
				return err
			}
			e, err := withUploads(cmd.Context(), a, c, items, func(urls []string) (*mako.Raw[mako.Entity], error) {
				in := mako.EntityInput{Name: name, ReferenceImages: addNew(nil, urls), FaceConsent: consent}
				e, createErr := c.CreateEntity(cmd.Context(), k, in)
				return e, lostAnswer(createErr)
			})
			if err != nil {
				return err
			}
			return a.printEntity(e)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "Name")
	cmd.Flags().StringArrayVar(&photos, "photo", nil, "Photo file or library key. Repeat for more")
	faceConsentFlag(cmd, k, &consent)
	_ = cmd.MarkFlagRequired("name")
	_ = cmd.MarkFlagRequired("photo")
	return cmd
}

// addNew adds the URLs that aren't in the list yet.
func addNew(photos, urls []string) []string {
	for _, u := range urls {
		if !slices.Contains(photos, u) {
			photos = append(photos, u)
		}
	}
	return photos
}

// photoURL is how the server stores a photo given as a library key.
func photoURL(arg string) string {
	if ref, err := mako.ParseAssetRef(arg); err == nil {
		return ref.Path()
	}
	return arg
}

type entityEdit struct {
	name        string
	add, remove []string
	cover       string
	consent     bool
}

func newEntityUpdateCmd(a *App, k mako.EntityKind) *cobra.Command {
	var edit entityEdit
	cmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Change the name, photos or cover",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("name") && strings.TrimSpace(edit.name) == "" {
				return usagef("--name can't be empty")
			}
			if edit.name == "" && len(edit.add)+len(edit.remove) == 0 && edit.cover == "" && !edit.consent {
				return usagef("nothing to change. See: mako %ss update --help", k)
			}
			return a.updateEntity(cmd.Context(), k, args[0], edit)
		},
	}
	f := cmd.Flags()
	f.StringVar(&edit.name, "name", "", "New name")
	f.StringArrayVar(&edit.add, "add-photo", nil, "Photo file or library key to add. Repeat for more")
	f.StringArrayVar(&edit.remove, "remove-photo", nil, "Photo to take off, as shown by get. Repeat for more")
	f.StringVar(&edit.cover, "cover", "", "Photo to use as the cover")
	faceConsentFlag(cmd, k, &edit.consent)
	return cmd
}

func (a *App) updateEntity(ctx context.Context, k mako.EntityKind, id string, edit entityEdit) error {
	if k == mako.Character && len(edit.add) > 0 {
		if err := needConsent(edit.consent, faceFlag, faceStatement); err != nil {
			return err
		}
	}
	adding, err := parseMedia("image", edit.add...)
	if err != nil {
		return err
	}
	c, err := a.connect(ctx)
	if err != nil {
		return err
	}
	current, err := c.Entity(ctx, k, id)
	if err != nil {
		return err
	}
	photos := slices.Clone(current.V.ReferenceImages)
	for _, arg := range edit.remove {
		i := slices.Index(photos, photoURL(arg))
		if i < 0 {
			return usagef("%s isn't one of its photos. See: mako %ss get %s", mako.Redact(arg), k, id)
		}
		photos = slices.Delete(photos, i, i+1)
	}
	switch total := len(photos) + len(adding); {
	case total == 0:
		return usagef("keep at least one photo")
	case len(adding) > 0 && total > maxPhotos:
		return usagef("a %s keeps up to %d photos, and this would make %d", k, maxPhotos, total)
	}
	newCover := slices.IndexFunc(adding, func(m media) bool { return m.arg == edit.cover })
	if edit.cover != "" && newCover < 0 && !slices.Contains(photos, photoURL(edit.cover)) {
		return usagef("the cover must be one of its photos")
	}

	updated, err := withUploads(ctx, a, c, adding, func(urls []string) (*mako.Raw[mako.Entity], error) {
		in := mako.EntityInput{Name: edit.name, FaceConsent: edit.consent}
		if len(edit.add)+len(edit.remove) > 0 {
			in.ReferenceImages = addNew(photos, urls)
		}
		if newCover >= 0 {
			in.ThumbnailURL = urls[newCover]
		} else if edit.cover != "" {
			in.ThumbnailURL = photoURL(edit.cover)
		}
		updated, updateErr := c.UpdateEntity(ctx, k, id, in)
		return updated, afterUpload(adding, updateErr)
	})
	if err != nil {
		return err
	}
	return a.printEntity(updated)
}

func newEntityDeleteCmd(a *App, k mako.EntityKind) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <id>...",
		Short: fmt.Sprintf("Delete %ss for good", k),
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			find := func(c *mako.Client, ids []string) ([]named, error) {
				var items []named
				for _, id := range ids {
					e, err := c.Entity(ctx, k, id)
					if err != nil {
						return nil, fmt.Errorf("%s: %w", id, err)
					}
					items = append(items, named{e.V.ID, e.V.Name})
				}
				return items, nil
			}
			return deleteItems(ctx, a, args, yes, string(k), find, func(c *mako.Client, id string) error {
				return c.DeleteEntity(ctx, k, id)
			})
		},
	}
	yesFlag(cmd, &yes)
	return cmd
}

func newMadeWithCmd(a *App, k mako.EntityKind) *cobra.Command {
	return &cobra.Command{
		Use:   "made-with <id>",
		Short: fmt.Sprintf("List the latest images and videos made with a %s", k),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.connect(cmd.Context())
			if err != nil {
				return err
			}
			items, err := c.MadeWith(cmd.Context(), k, args[0])
			if err != nil {
				return err
			}
			type row struct {
				Key    string `json:"key"`
				Prompt string `json:"prompt"`
			}
			rows := make([]row, len(items))
			for i, item := range items {
				rows[i] = row{item.V.Type + ":" + item.V.ID, shorten(item.V.Prompt)}
			}
			return a.printRows(items, rows)
		},
	}
}

func newSheetCmd(a *App, k mako.EntityKind) *cobra.Command {
	return newGroup("sheet", "Build, approve, edit or delete the reference sheet",
		newSheetBuildCmd(a, k), newSheetReviewCmd(a, k, true), newSheetReviewCmd(a, k, false), newSheetDeleteCmd(a, k))
}

func newSheetReviewCmd(a *App, k mako.EntityKind, approve bool) *cobra.Command {
	var details string
	cmd := &cobra.Command{
		Use:   "edit <id>",
		Short: "Change the details list without approving",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var spec *string
			if cmd.Flags().Changed("details") {
				text, err := a.text(cmd.Context(), details)
				if err != nil {
					return err
				}
				spec = &text
			}
			c, err := a.connect(cmd.Context())
			if err != nil {
				return err
			}
			sheet, err := c.ReviewSheet(cmd.Context(), k, args[0], approve, spec)
			if err != nil {
				return err
			}
			return a.printRows(sheet, sheet.V)
		},
	}
	cmd.Flags().StringVar(&details, "details", "", `Details list, or "-" to read it from stdin. Empty clears it`)
	if approve {
		cmd.Use, cmd.Short = "approve <id>", "Use the sheet in place of the photos from now on"
	} else {
		_ = cmd.MarkFlagRequired("details")
	}
	return cmd
}

func newSheetDeleteCmd(a *App, k mako.EntityKind) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete the sheet for good and go back to the photos",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := a.connect(ctx)
			if err != nil {
				return err
			}
			e, err := c.Entity(ctx, k, args[0])
			if err != nil {
				return err
			}
			if e.V.SheetState == "none" {
				return failf(ExitNotFound, "%q has no reference sheet", e.V.Name)
			}
			if err = a.confirm(ctx, yes, fmt.Sprintf("Delete the reference sheet of %q for good?", e.V.Name)); err != nil {
				return err
			}
			if err = c.DeleteSheet(ctx, k, e.V.ID); err != nil {
				return err
			}
			return a.print(struct {
				ID    string `json:"id"`
				Sheet string `json:"sheetState"`
			}{e.V.ID, "none"})
		},
	}
	yesFlag(cmd, &yes)
	return cmd
}

func newVoiceCmd(a *App) *cobra.Command {
	return newGroup("voice", "Set or remove a character's voice", newVoiceSetCmd(a), newVoiceRemoveCmd(a))
}

func newVoiceSetCmd(a *App) *cobra.Command {
	var name string
	var consent bool
	cmd := &cobra.Command{
		Use:   "set <id> <audio>",
		Short: "Set or replace the voice sample",
		Long: `Set or replace the voice sample used to clone a character's voice.

The audio is a file on this computer, which is uploaded first, or a key from: mako assets list --kind audio`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := needConsent(consent, voiceFlag, voiceStatement); err != nil {
				return err
			}
			items, err := parseMedia("audio", args[1])
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			c, err := a.connect(ctx)
			if err != nil {
				return err
			}
			if _, err = c.Entity(ctx, mako.Character, args[0]); err != nil { // before uploading for nothing
				return err
			}
			if name == "" && items[0].url == "" {
				name = filepath.Base(args[1])
			}
			v, err := withUploads(ctx, a, c, items, func(urls []string) (*mako.Raw[mako.Voice], error) {
				v, setErr := c.SetVoice(ctx, args[0], mako.Voice{URL: urls[0], Name: name, Consent: consent})
				return v, afterUpload(items, setErr)
			})
			if err != nil {
				return err
			}
			return a.print(v)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "Name to show for the sample (default the file name)")
	cmd.Flags().BoolVar(&consent, voiceFlag, false, "Say that "+voiceStatement)
	return cmd
}

func newVoiceRemoveCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "remove <id>",
		Short: "Take the voice sample off a character",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.connect(cmd.Context())
			if err != nil {
				return err
			}
			if err := c.RemoveVoice(cmd.Context(), args[0]); err != nil {
				return err
			}
			return a.print(struct {
				ID    string  `json:"id"`
				Voice *string `json:"voiceSampleUrl"`
			}{ID: args[0]})
		},
	}
}
