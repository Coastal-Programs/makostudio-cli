package commands

import (
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/Coastal-Programs/makostudio-cli/internal/mako"
	"github.com/spf13/cobra"
)

// NewPromptsCmd groups the saved prompt commands.
func NewPromptsCmd(a *App) *cobra.Command {
	return newGroup("prompts", "Manage saved prompts",
		newPromptsListCmd(a), newPromptsImproveCmd(a), newPromptsCreateCmd(a), newPromptsRenameCmd(a), newPromptsDeleteCmd(a))
}

type promptRow struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Prompt  string `json:"prompt"`
	Created string `json:"created"`
}

func newPromptRow(p mako.Prompt) promptRow {
	return promptRow{p.ID, p.Title, shorten(p.Prompt), p.CreatedAt}
}

func newPromptsListCmd(a *App) *cobra.Command {
	var limit int
	var cursor string
	var all bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List saved prompts, newest first",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if limit < 1 || limit > 100 {
				return usagef("--limit must be from 1 to 100")
			}
			c, err := a.connect(cmd.Context())
			if err != nil {
				return err
			}
			get := func(cursor string) (*mako.Page[mako.Raw[mako.Prompt]], error) {
				q := url.Values{"limit": {strconv.Itoa(limit)}}
				if cursor != "" {
					q.Set("cursor", cursor)
				}
				return c.Prompts(cmd.Context(), q)
			}
			page, err := get(cursor)
			if err != nil {
				return err
			}
			if all {
				if err = page.AddRest(get); err != nil {
					return err
				}
			}
			a.noteMore(page.HasMore, page.NextCursor)
			rows := make([]promptRow, len(page.Data))
			for i, p := range page.Data {
				rows[i] = newPromptRow(p.V)
			}
			return a.printRows(page, rows)
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 50, "Prompts per page, up to 100")
	cmd.Flags().StringVar(&cursor, "cursor", "", "Continue from nextCursor of an earlier page")
	cmd.Flags().BoolVar(&all, "all", false, "Get every page")
	return cmd
}

func newPromptsImproveCmd(a *App) *cobra.Command {
	var in mako.ImproveInput
	var start string
	var yes bool
	cmd := &cobra.Command{
		Use:   "improve <prompt>",
		Short: "Rewrite a prompt for one model",
		Long: `Rewrite a prompt for one model. Use "-" to read the prompt from stdin. Nothing is saved.

It uses your ChatGPT plan when that is connected, or else the workspace's Claude key, so it
may cost money. It asks first, and scripts have to pass --yes.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			var err error
			if in.Prompt, err = a.text(ctx, args[0]); err != nil {
				return err
			}
			if strings.TrimSpace(in.Prompt) == "" {
				return usagef("the prompt can't be empty")
			}
			if start != "" {
				in.Settings = map[string]string{"start": start}
			}
			s, err := a.open(ctx)
			if err != nil {
				return err
			}
			if err = s.needCreate(); err != nil {
				return err
			}
			if err = s.needBilling(); err != nil {
				return err
			}
			if !s.me.Connections.ChatGPT && !s.me.Connections.Anthropic {
				return withExit(ExitAccount, codeNoKey, errors.New("this needs a ChatGPT plan or a Claude key. Connect one in Settings, Connections"))
			}
			question := "This uses the workspace's Claude key, which may cost money."
			if s.me.Connections.ChatGPT {
				question = "This uses your ChatGPT plan."
			}
			if err = a.confirm(ctx, yes, question+" Go ahead?"); err != nil {
				return err
			}
			out, err := s.ImprovePrompt(ctx, in)
			if err != nil {
				return lostAnswer(err)
			}
			return a.printRows(out, out.V)
		},
	}
	cmd.Flags().StringVar(&in.TargetModel, "model", "", "Image or video model the prompt is for. See: mako models")
	cmd.Flags().StringVar(&start, "start", "", "What a video starts from: text, image or first-last-frame")
	cmd.Flags().StringArrayVar(&in.CharacterIDs, "character", nil, "Character ID in the shot. Repeat for more")
	cmd.Flags().StringArrayVar(&in.ProductIDs, "product", nil, "Product ID in the shot. Repeat for more")
	yesFlag(cmd, &yes)
	_ = cmd.MarkFlagRequired("model")
	return cmd
}

func newPromptsCreateCmd(a *App) *cobra.Command {
	var title, prompt, image string
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Save a prompt with an example image",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			text, err := a.text(ctx, prompt)
			if err != nil {
				return err
			}
			if strings.TrimSpace(title) == "" || strings.TrimSpace(text) == "" {
				return usagef("--title and --prompt can't be empty")
			}
			items := []media{{arg: image, url: image}} // the server copies https images itself
			if !strings.HasPrefix(image, "https://") {
				if items, err = parseMedia("image", image); err != nil {
					return err
				}
			}
			c, err := a.connect(ctx)
			if err != nil {
				return err
			}
			p, err := withUploads(ctx, a, c, items, func(urls []string) (*mako.Raw[mako.Prompt], error) {
				p, createErr := c.CreatePrompt(ctx, title, text, urls[0])
				return p, lostAnswer(createErr)
			})
			if err != nil {
				return err
			}
			return a.printRows(p, newPromptRow(p.V))
		},
	}
	cmd.Flags().StringVar(&title, "title", "", "Title")
	cmd.Flags().StringVar(&prompt, "prompt", "", `Prompt text, or "-" to read it from stdin`)
	cmd.Flags().StringVar(&image, "image", "", "Example image: a file, a library key or an https link")
	for _, name := range []string{"title", "prompt", "image"} {
		_ = cmd.MarkFlagRequired(name)
	}
	return cmd
}

func findPrompts(cmd *cobra.Command) func(*mako.Client, []string) ([]named, error) {
	return func(c *mako.Client, ids []string) ([]named, error) {
		get := func(cursor string) (*mako.Page[mako.Raw[mako.Prompt]], error) {
			q := url.Values{"limit": {"100"}}
			if cursor != "" {
				q.Set("cursor", cursor)
			}
			return c.Prompts(cmd.Context(), q)
		}
		page, err := get("")
		if err != nil {
			return nil, err
		}
		if err = page.AddRest(get); err != nil {
			return nil, err
		}
		return pick(ids, page.Data, func(p mako.Raw[mako.Prompt]) named { return named{p.V.ID, p.V.Title} },
			"no saved prompt has this ID. See: mako prompts list")
	}
}

func newPromptsRenameCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "rename <id> <title>",
		Short: "Change a prompt's title",
		Long:  "Change a prompt's title. To change its text, save a new prompt and delete the old one.",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(args[1]) == "" {
				return usagef("the title can't be empty")
			}
			c, err := a.connect(cmd.Context())
			if err != nil {
				return err
			}
			if _, err = findPrompts(cmd)(c, args[:1]); err != nil {
				return err
			}
			if err = c.RenamePrompt(cmd.Context(), args[0], args[1]); err != nil {
				return err
			}
			return a.print(struct {
				ID    string `json:"id"`
				Title string `json:"title"`
			}{args[0], args[1]})
		},
	}
}

func newPromptsDeleteCmd(a *App) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <id>...",
		Short: "Delete saved prompts for good",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return deleteItems(cmd.Context(), a, args, yes, "prompt", findPrompts(cmd), func(c *mako.Client, id string) error {
				return c.DeletePrompt(cmd.Context(), id)
			})
		},
	}
	yesFlag(cmd, &yes)
	return cmd
}

// NewQuotesCmd groups the quote commands.
func NewQuotesCmd(a *App) *cobra.Command {
	return newGroup("quotes", "Manage quotes for talking characters",
		newQuotesListCmd(a), newQuotesCreateCmd(a), newQuotesUpdateCmd(a), newQuotesDeleteCmd(a))
}

type quoteRow struct {
	ID      string `json:"id"`
	Text    string `json:"text"`
	Created string `json:"created"`
}

func (a *App) printQuotes(quotes []mako.Raw[mako.Quote]) error {
	rows := make([]quoteRow, len(quotes))
	for i, q := range quotes {
		rows[i] = quoteRow{q.V.ID, q.V.Text, q.V.CreatedAt}
	}
	return a.printRows(quotes, rows)
}

func newQuotesListCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List quotes, newest first",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.connect(cmd.Context())
			if err != nil {
				return err
			}
			quotes, err := c.Quotes(cmd.Context())
			if err != nil {
				return err
			}
			return a.printQuotes(quotes)
		},
	}
}

func newQuotesCreateCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "create <text>...",
		Short: "Save one or more quotes",
		Long:  `Save one or more quotes. Use "-" on its own to read them from stdin, one per line.`,
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 && args[0] == "-" {
				text, err := a.text(cmd.Context(), "-")
				if err != nil {
					return err
				}
				args = nil
				for line := range strings.Lines(text) {
					if line = strings.TrimSpace(line); line != "" {
						args = append(args, line)
					}
				}
				if len(args) == 0 {
					return usagef("there are no quotes on stdin")
				}
			}
			c, err := a.connect(cmd.Context())
			if err != nil {
				return err
			}
			quotes, err := c.CreateQuotes(cmd.Context(), args)
			if err != nil {
				return err
			}
			return a.printQuotes(quotes)
		},
	}
}

func newQuotesUpdateCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "update <id> <text>",
		Short: "Change a quote",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			text := strings.TrimSpace(args[1])
			c, err := a.connect(cmd.Context())
			if err != nil {
				return err
			}
			if err := c.UpdateQuote(cmd.Context(), args[0], text); err != nil {
				return err
			}
			return a.print(struct {
				ID   string `json:"id"`
				Text string `json:"text"`
			}{args[0], text})
		},
	}
}

func newQuotesDeleteCmd(a *App) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <id>...",
		Short: "Delete quotes for good",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			find := func(c *mako.Client, ids []string) ([]named, error) {
				quotes, err := c.Quotes(cmd.Context())
				if err != nil {
					return nil, err
				}
				return pick(ids, quotes, func(q mako.Raw[mako.Quote]) named { return named{q.V.ID, q.V.Text} },
					"no quote has this ID. See: mako quotes list")
			}
			return deleteItems(cmd.Context(), a, args, yes, "quote", find, func(c *mako.Client, id string) error {
				return c.DeleteQuote(cmd.Context(), id)
			})
		},
	}
	yesFlag(cmd, &yes)
	return cmd
}
