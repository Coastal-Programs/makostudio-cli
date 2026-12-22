package commands

import (
	"errors"

	"github.com/jakeschepis/makostudio-cli/internal/mako"
	"github.com/spf13/cobra"
)

func newLinkPreviewCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "preview <link>",
		Short: "Show what a product page offers, without saving anything",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.connect(cmd.Context())
			if err != nil {
				return err
			}
			p, err := c.PreviewLink(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return a.print(p)
		},
	}
}

func newLinkImportCmd(a *App) *cobra.Command {
	const flag = "confirm-product-rights"
	const statement = "you own this product, or have permission to use its photos, name and logo, and anyone shown agreed"
	const defaultPhotos = 4 // as many as the app ticks to start with
	var name, description string
	var photos []string
	var noLogo, workflow, consent, yes bool
	cmd := &cobra.Command{
		Use:   "import <link>",
		Short: "Save a product from its web page",
		Long: `Save a product from its web page.

The name, description, logo and first 4 photos come from the page. See them first with:
mako products preview <link>`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := needConsent(consent, flag, statement); err != nil {
				return err
			}
			ctx := cmd.Context()
			if workflow {
				question := "Writing the ad wording uses your Claude key (about a cent) or ChatGPT plan. Go ahead?"
				if err := a.confirm(ctx, yes, question); err != nil {
					return err
				}
			}
			c, err := a.connect(ctx)
			if err != nil {
				return err
			}
			page, err := c.PreviewLink(ctx, args[0])
			if err != nil {
				return err
			}
			in := mako.LinkImport{
				URL: page.SourceURL, Name: page.Name, Description: page.Description, PhotoURLs: photos,
				Colours: page.Colours, RightsConfirmed: consent, MakeWorkflow: workflow,
			}
			if page.Brand != nil {
				in.Brand = *page.Brand
			}
			if page.Logo != nil && !noLogo {
				in.LogoURL = page.Logo.URL
			}
			if cmd.Flags().Changed("name") {
				in.Name = name
			}
			if cmd.Flags().Changed("description") {
				in.Description = description
			}
			if len(photos) == 0 {
				for _, p := range page.Photos[:min(len(page.Photos), defaultPhotos)] {
					in.PhotoURLs = append(in.PhotoURLs, p.URL)
				}
			}
			switch {
			case in.Name == "":
				return errors.New("the page has no product name. Add --name")
			case len(in.PhotoURLs) == 0:
				return errors.New("the page has no photos we can use. Add --photo, or use: mako products create")
			}
			out, err := c.ImportLink(ctx, in)
			if err != nil {
				return err
			}
			if n := len(out.FailedPhotos); n > 0 {
				a.notef("%d of %d photos couldn't be saved.", n, len(in.PhotoURLs))
			}
			return a.print(out)
		},
	}
	f := cmd.Flags()
	f.StringVar(&name, "name", "", "Name to use instead of the page's")
	f.StringVar(&description, "description", "", "Description to use instead of the page's")
	f.StringArrayVar(&photos, "photo", nil, "Photo link from the preview to use instead of the first 4. Repeat for more")
	f.BoolVar(&noLogo, "no-logo", false, "Leave out the logo")
	f.BoolVar(&workflow, "workflow", false, "Also draft an ad workflow. Its wording uses your Claude key (about a cent) or ChatGPT plan")
	f.BoolVar(&consent, flag, false, "Say that "+statement)
	yesFlag(cmd, &yes)
	return cmd
}
