package commands

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/Coastal-Programs/makostudio-cli/internal/mako"
	"github.com/spf13/cobra"
)

const maxTextInput = 1 << 20

// readIn runs read on a.In. A read can't be interrupted, so it waits for that or
// ctx, whichever ends first.
func (a *App) readIn(ctx context.Context, read func(io.Reader) (string, error)) (string, error) {
	type result struct {
		text string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		text, err := read(a.In)
		done <- result{text, err}
	}()
	select {
	case r := <-done:
		if r.err != nil && !errors.Is(r.err, io.EOF) {
			return "", fmt.Errorf("reading the input: %w", r.err)
		}
		return strings.TrimSpace(r.text), nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func readLine(in io.Reader) (string, error) {
	return bufio.NewReader(io.LimitReader(in, 4096)).ReadString('\n')
}

// text returns value, or all of stdin when value is "-".
func (a *App) text(ctx context.Context, value string) (string, error) {
	if value != "-" {
		return value, nil
	}
	return a.readIn(ctx, func(in io.Reader) (string, error) {
		b, err := io.ReadAll(io.LimitReader(in, maxTextInput+1))
		if len(b) > maxTextInput {
			return "", usagef("it is too long")
		}
		return string(b), err
	})
}

func yesFlag(cmd *cobra.Command, yes *bool) {
	cmd.Flags().BoolVarP(yes, "yes", "y", false, "Don't ask first")
}

// confirm asks before something that costs money or can't be undone.
func (a *App) confirm(ctx context.Context, yes bool, question string) error {
	if yes {
		return nil
	}
	if !a.Interactive {
		return failf(ExitConfirm, "%s Add --yes to go ahead", question)
	}
	_, _ = fmt.Fprintf(a.Err, "%s [y/N] ", question)
	answer, err := a.readIn(ctx, readLine)
	if err != nil {
		return err
	}
	if answer = strings.ToLower(answer); answer != "y" && answer != "yes" {
		return withExit(ExitConfirm, "DECLINED", errors.New("cancelled. Nothing was changed"))
	}
	return nil
}

// needConsent stops until the user has given a permission the CLI can't assume.
func needConsent(given bool, flag, statement string) error {
	if given {
		return nil
	}
	return withExit(ExitConfirm, codeRights, fmt.Errorf("add --%s if this is true: %s", flag, statement))
}

// media is a library item, or a local file still to upload.
type media struct {
	arg string
	url string // empty for a local file
}

// parseMedia reads library keys and local file names, which must all be of kind.
func parseMedia(kind string, args ...string) ([]media, error) {
	out := make([]media, 0, len(args))
	for _, arg := range args {
		found := mako.MediaKind(arg)
		m := media{arg: arg}
		if ref, err := mako.ParseAssetRef(arg); err == nil {
			m.url = ref.Path()
			if ref.Type != "file" {
				found = ref.Type
			}
		} else if strings.Contains(arg, "://") {
			return nil, usagef("%s is a web link. Save the file first, then use its name", mako.Redact(arg))
		} else if err := mako.CheckUpload(arg); err != nil {
			return nil, err
		}
		if found != kind {
			return nil, usagef("%s isn't %s", arg, map[string]string{"image": "an image", "video": "a video", "audio": "an audio file"}[kind])
		}
		out = append(out, m)
	}
	return out, nil
}

// withUploads uploads the local files and gives use the URL of each item. If
// anything fails, it says what was uploaded, so nobody uploads it twice.
func withUploads[T any](ctx context.Context, a *App, c *mako.Client, items []media, use func(urls []string) (T, error)) (out T, err error) {
	var keys []string
	defer func() {
		if err != nil && len(keys) > 0 {
			a.notef("Already in the library, so use these instead of the files: %s", strings.Join(keys, " "))
		}
	}()
	urls := make([]string, len(items))
	for i, m := range items {
		if first := slices.IndexFunc(items[:i], func(o media) bool { return o.arg == m.arg }); first >= 0 {
			urls[i] = urls[first]
			continue
		}
		if urls[i] = m.url; m.url != "" {
			continue
		}
		if urls[i], err = c.Upload(ctx, m.arg); err != nil {
			return out, fmt.Errorf("%s: %w", m.arg, lostAnswer(err))
		}
		keys = append(keys, "file:"+urls[i])
	}
	return use(urls)
}

// afterUpload marks a lost answer as unknown when local files went up first:
// running the command again would upload them a second time.
func afterUpload(items []media, err error) error {
	if slices.ContainsFunc(items, func(m media) bool { return m.url == "" }) {
		return lostAnswer(err)
	}
	return err
}

// named is an item as shown before it is deleted.
type named struct{ id, name string }

// deleteItems deletes items for good, once every ID is found and the user agrees.
// The server says yes to IDs that don't exist, so find has to catch those.
func deleteItems(ctx context.Context, a *App, ids []string, yes bool, noun string,
	find func(c *mako.Client, ids []string) ([]named, error),
	remove func(c *mako.Client, id string) error,
) error {
	var unique []string
	for _, id := range ids {
		if !slices.Contains(unique, id) {
			unique = append(unique, id)
		}
	}
	c, err := a.connect(ctx)
	if err != nil {
		return err
	}
	items, err := find(c, unique)
	if err != nil {
		return err
	}
	names := make([]string, len(items))
	for i, item := range items {
		names[i] = fmt.Sprintf("%q", shorten(item.name))
	}
	if len(items) > 1 {
		noun = fmt.Sprintf("%d %ss", len(items), noun)
	}
	if err = a.confirm(ctx, yes, fmt.Sprintf("Delete %s for good: %s?", noun, strings.Join(names, ", "))); err != nil {
		return err
	}
	type row struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Deleted bool   `json:"deleted"`
	}
	return eachItem(ctx, a, items, func(_ context.Context, item named) (row, error) {
		if err := remove(c, item.id); err != nil {
			return row{}, fmt.Errorf("%s: %w", item.id, err)
		}
		return row{item.id, item.name, true}, nil
	})
}

// pick finds each ID in a list.
func pick[T any](ids []string, list []T, describe func(T) named, missing string) ([]named, error) {
	out := make([]named, 0, len(ids))
	for _, id := range ids {
		i := slices.IndexFunc(list, func(item T) bool { return describe(item).id == id })
		if i < 0 {
			return nil, failf(ExitNotFound, "%s: %s", mako.Redact(id), missing)
		}
		out = append(out, describe(list[i]))
	}
	return out, nil
}

const titleMax = 60

// shorten fits text in a table cell or a question.
func shorten(s string) string {
	if r := []rune(s); len(r) > titleMax {
		return string(r[:titleMax-1]) + "…"
	}
	return s
}
