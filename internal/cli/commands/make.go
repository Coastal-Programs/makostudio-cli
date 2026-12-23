package commands

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/jakeschepis/makostudio-cli/internal/mako"
	"github.com/spf13/cobra"
)

const (
	voiceFlag      = "confirm-voice-rights"
	voiceStatement = "this is your own voice, or you have the speaker's permission to clone and use it"

	modeText   = "text-to-video"
	modeImage  = "image-to-video"
	modeFrames = "first-last-frame"
)

func needText(in map[string]any, name, flag string) error {
	if s, _ := in[name].(string); strings.TrimSpace(s) == "" {
		return fmt.Errorf("add --%s", flag)
	}
	return nil
}

// NewImageCmd makes images.
func NewImageCmd(a *App) *cobra.Command {
	var refs []string
	cmd := &cobra.Command{Use: "image", Short: "Make images", Args: cobra.NoArgs}
	m := newMaker(a, cmd, "image")
	m.str("prompt", "prompt", `What to make, or "-" to read it from stdin`)
	m.str("model", "model", "Model ID from: mako models --kind image")
	m.str("aspect-ratio", "aspectRatio", "Shape, such as 16:9")
	m.str("resolution", "resolution", "Size, such as 2K")
	m.str("format", "outputFormat", "File type, such as png")
	m.integer("count", "numImages", "How many to make")
	m.list("character", "characterIds", "Character ID to show. Repeat for more")
	m.list("product", "productIds", "Product ID to show. Repeat for more")
	m.boolean("web-search", "enableWebSearch", "Let the model look things up")
	m.integer("seed", "seed", "Number that makes results repeatable")
	cmd.Flags().StringArrayVar(&refs, "image", nil, "Reference image file or library key. Repeat for more")
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		ctx := cmd.Context()
		in, err := m.input(ctx)
		if err != nil {
			return err
		}
		if err = errors.Join(m.text(ctx, in, "prompt"), needText(in, "prompt", "prompt")); err != nil {
			return err
		}
		files, err := parseMedia("image", refs...)
		if err != nil {
			return err
		}
		return m.make(cmd, in, files, func(in map[string]any, urls []string) {
			if len(urls) > 0 {
				in["imageUrls"] = urls
			}
		})
	}
	return cmd
}

// NewVideoCmd makes videos and works on existing ones.
func NewVideoCmd(a *App) *cobra.Command {
	var start, end string
	cmd := &cobra.Command{
		Use:   "video",
		Short: "Make a video, or edit, caption, swap or upgrade one",
		Long: `Make a video from a prompt, images or both. Settings you leave out are the ones the app
starts with for that model.`,
		Args: cobra.NoArgs,
	}
	m := newMaker(a, cmd, "video")
	m.str("prompt", "prompt", `What happens, or "-" to read it from stdin`)
	m.str("model", "model", "Model ID from: mako models --kind video")
	m.str("aspect-ratio", "aspectRatio", "Shape, such as 16:9")
	m.str("duration", "duration", "Length in seconds")
	m.str("resolution", "resolution", "Size, such as 1080p")
	m.boolean("audio", "audioEnabled", "Make sound too. Use --audio=false to turn it off")
	m.boolean("enhance", "enhanceEnabled", "Let the model improve the prompt")
	m.str("negative-prompt", "negativePrompt", "What to keep out")
	m.list("character", "characterIds", "Character ID to show. Repeat for more")
	m.list("product", "productIds", "Product ID to show. Repeat for more")
	m.integer("seed", "seed", "Number that makes results repeatable")
	cmd.Flags().StringVar(&start, "start-image", "", "First frame: an image file or library key")
	cmd.Flags().StringVar(&end, "end-image", "", "Last frame: an image file or library key")
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		ctx := cmd.Context()
		in, err := m.input(ctx)
		if err != nil {
			return err
		}
		if err = m.text(ctx, in, "prompt"); err != nil {
			return err
		}
		if _, shots := in["shots"]; !shots { // a shot list has its own prompts
			if err = needText(in, "prompt", "prompt"); err != nil {
				return err
			}
		}
		var given []string
		for _, f := range []string{start, end} {
			if f != "" {
				given = append(given, f)
			}
		}
		files, err := parseMedia("image", given...)
		if err != nil {
			return err
		}
		s, err := m.start(ctx)
		if err != nil {
			return err
		}
		id, _ := in["model"].(string)
		model, err := findModel(cmd, s, "video", id)
		if err != nil {
			return err
		}
		if err = videoSettings(in, model, start != "", end != ""); err != nil {
			return err
		}
		return m.run(ctx, s, in, files, func(urls []string) {
			if start != "" {
				in["imageUrl"], urls = urls[0], urls[1:]
			}
			if end != "" {
				in["endImageUrl"] = urls[0]
			}
			if in["mode"] == modeFrames {
				in["firstFrameUrl"], in["lastFrameUrl"] = in["imageUrl"], in["endImageUrl"]
			}
		})
	}
	cmd.AddCommand(newVideoEditCmd(a), newCaptionsCmd(a), newSwapCmd(a), newUpgradeCmd(a), newLastFrameCmd(a))
	return cmd
}

// findModel reads a model from the server's list. There is no default, because
// models differ a lot in price.
func findModel(cmd *cobra.Command, s *session, kind, id string) (mako.Model, error) {
	models, err := s.Models(cmd.Context())
	if err != nil {
		return mako.Model{}, err
	}
	var current []string
	for _, m := range models {
		if m.Kind != kind {
			continue
		}
		if m.ID == id {
			return m, nil
		}
		if !m.Legacy {
			current = append(current, m.ID)
		}
	}
	if id == "" {
		return mako.Model{}, fmt.Errorf("add --model. Choose from: %s", strings.Join(current, ", "))
	}
	return mako.Model{}, fmt.Errorf("there is no %s model %q. Choose from: %s", kind, id, strings.Join(current, ", "))
}

func hasText(in map[string]any, name string) bool {
	s, _ := in[name].(string)
	return strings.TrimSpace(s) != ""
}

// onlyID is the ID in a list of one, which is a []any when it came from --input.
func onlyID(list any) (string, bool) {
	switch ids := list.(type) {
	case []string:
		if len(ids) == 1 {
			return ids[0], true
		}
	case []any:
		if len(ids) == 1 {
			id, ok := ids[0].(string)
			return id, ok
		}
	}
	return "", false
}

// videoSettings fills in what the app's own form would send. startFlag and endFlag
// say which frames are still to be uploaded.
func videoSettings(in map[string]any, model mako.Model, startFlag, endFlag bool) error {
	_, modeGiven := in["mode"]
	given := maps.Clone(in)
	maps.Copy(in, model.Defaults)
	maps.Copy(in, given)
	if _, ok := given["generateAudio"]; !ok && in["generateAudio"] != nil {
		in["generateAudio"] = in["audioEnabled"] // the same switch under another name
	}
	// Models that take no reference photos may still take one character.
	if id, ok := onlyID(in["characterIds"]); ok && model.MaxReferenceImages == 0 {
		delete(in, "characterIds")
		in["characterId"] = id
	}
	// The app sends these pairs together, so a file may have either name.
	for from, to := range map[string]string{"firstFrameUrl": "imageUrl", "lastFrameUrl": "endImageUrl"} {
		if hasText(in, from) && !hasText(in, to) {
			in[to] = in[from]
		}
	}
	start, end := startFlag || hasText(in, "imageUrl"), endFlag || hasText(in, "endImageUrl")
	if !modeGiven || startFlag || endFlag {
		switch {
		case end && slices.Contains(model.Modes, modeFrames):
			in["mode"] = modeFrames
		case start || end:
			in["mode"] = modeImage
		default:
			in["mode"] = modeText
		}
	}
	return checkMode(in["mode"], model, start, end)
}

// checkMode refuses a mode the model doesn't list, or frames it can't use. The price
// check lets both through, and then the job fails or makes a paid clip without them.
func checkMode(given any, model mako.Model, start, end bool) error {
	if len(model.Modes) == 0 {
		return nil
	}
	if end && !model.EndFrame {
		return fmt.Errorf("%s doesn't use an end frame. Take it out, or choose another --model", model.ID)
	}
	mode, _ := given.(string)
	listed, twoFrames := slices.Contains(model.Modes, mode), slices.Contains(model.Modes, modeFrames)
	var needStart, needEnd bool
	switch {
	case mode == modeText:
		needStart = !listed
	case mode == modeImage && listed:
		needStart = !end || !model.EndFrameAlone
	case mode == modeImage:
		needStart, needEnd = twoFrames, twoFrames
	case mode == modeFrames:
		needStart, needEnd = listed, listed
	}
	switch {
	case needStart && !start:
		return fmt.Errorf("%s needs a start frame. Add --start-image, or imageUrl in --input", model.ID)
	case needEnd && !end:
		return fmt.Errorf("%s needs an end frame. Add --end-image, or endImageUrl in --input", model.ID)
	case !listed:
		return fmt.Errorf("%s can't do the mode %q with these frames. It can do: %s", model.ID, mode, strings.Join(model.Modes, ", "))
	}
	return nil
}

// clipCmd is a command that works on one clip.
func clipCmd(a *App, kind, use, short string) (*cobra.Command, *maker) {
	cmd := &cobra.Command{Use: use, Short: short, Args: cobra.ExactArgs(1)}
	return cmd, newMaker(a, cmd, kind)
}

func newCaptionsCmd(a *App) *cobra.Command {
	cmd, m := clipCmd(a, "captions", "captions <clip>", "Add captions to a clip")
	m.str("style", "style", "Caption style")
	m.str("position", "position", "Where the captions go")
	m.boolean("highlight", "highlight", "Highlight each word as it is said. Use --highlight=false to turn it off")
	m.str("language", "language", "Language code (default: work it out)")
	m.list("keyterm", "keyterms", "Name or word to spell right. Repeat for more")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return m.runOnClips(cmd, args, func(in map[string]any, urls []string) { in["sourceUrl"] = urls[0] })
	}
	return cmd
}

// runOnClips is make for commands whose arguments are all clips.
func (m *maker) runOnClips(cmd *cobra.Command, args []string, fill func(in map[string]any, urls []string)) error {
	in, err := m.input(cmd.Context())
	if err != nil {
		return err
	}
	files, err := parseMedia("video", args...)
	if err != nil {
		return err
	}
	return m.make(cmd, in, files, fill)
}

// make starts and runs, for commands that need nothing from the server first.
func (m *maker) make(cmd *cobra.Command, in map[string]any, files []media, fill func(in map[string]any, urls []string)) error {
	s, err := m.start(cmd.Context())
	if err != nil {
		return err
	}
	return m.run(cmd.Context(), s, in, files, func(urls []string) {
		if fill != nil {
			fill(in, urls)
		}
	})
}

func newSwapCmd(a *App) *cobra.Command {
	const statement = "you have permission to edit the people in this clip"
	var consent bool
	cmd, m := clipCmd(a, "swap", "swap <clip>", "Swap people or things in a clip, or restyle it")
	m.str("model", "engine", "Model ID from: mako models --kind swap")
	m.str("prompt", "prompt", "What to change")
	m.list("character", "characterIds", "Character ID to put in. Repeat for more")
	m.list("product", "productIds", "Product ID to put in. Repeat for more")
	m.str("resolution", "resolution", "Size, such as 1080p")
	m.boolean("keep-audio", "keepAudio", "Keep the clip's sound. Use --keep-audio=false to drop it")
	m.boolean("enhance-realism", "enhanceRealism", "Make the result look more real")
	m.integer("seed", "seed", "Number that makes results repeatable")
	cmd.Flags().BoolVar(&consent, faceFlag, false, "Say that "+statement)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if err := needConsent(consent, faceFlag, statement); err != nil {
			return err
		}
		in, err := m.input(cmd.Context())
		if err != nil {
			return err
		}
		if !hasText(in, "engine") {
			return errors.New("add --model. Choose one from: mako models --kind swap")
		}
		files, err := parseMedia("video", args...)
		if err != nil {
			return err
		}
		return m.make(cmd, in, files, func(in map[string]any, urls []string) {
			in["sourceUrl"], in["consent"] = urls[0], consent
		})
	}
	return cmd
}

// videoID takes a library key or a plain ID.
func videoID(arg string) string { return strings.TrimPrefix(arg, "video:") }

func newUpgradeCmd(a *App) *cobra.Command {
	cmd, m := clipCmd(a, "upgrade", "upgrade <video>", "Turn a draft into the full-quality clip")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		in, err := m.input(cmd.Context())
		if err != nil {
			return err
		}
		in["videoId"] = videoID(args[0])
		return m.make(cmd, in, nil, nil)
	}
	return cmd
}

func newLastFrameCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "last-frame <video>",
		Short: "Save a video's last frame as an image, to start the next clip from",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.connect(cmd.Context())
			if err != nil {
				return err
			}
			u, err := c.LastFrame(cmd.Context(), videoID(args[0]))
			if err != nil {
				return err
			}
			return a.print(struct {
				Key string `json:"key"`
				URL string `json:"url"`
			}{"file:" + u, u})
		},
	}
}

func newVideoEditCmd(a *App) *cobra.Command {
	return newGroup("edit", "Join, trim or add a voiceover to clips", newJoinCmd(a), newTrimCmd(a), newAddVoiceoverCmd(a))
}

func newJoinCmd(a *App) *cobra.Command {
	var transition string
	var seconds float64
	cmd := &cobra.Command{Use: "join <clip> <clip>...", Short: "Join clips into one", Args: cobra.MinimumNArgs(2)}
	m := newMaker(a, cmd, "edit")
	m.str("aspect-ratio", "aspectRatio", "Shape of the result, such as 16:9")
	cmd.Flags().StringVar(&transition, "transition", "", "Transition between the clips, such as crossfade")
	cmd.Flags().Float64Var(&seconds, "transition-seconds", 0, "How long each transition takes")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		timed := cmd.Flags().Changed("transition-seconds")
		if timed && transition == "" {
			return errors.New("--transition-seconds needs --transition")
		}
		return m.runOnClips(cmd, args, func(in map[string]any, urls []string) {
			in["operation"], in["videoUrls"] = "concat", urls
			if transition != "" {
				in["operation"], in["transitionType"] = "transition", transition
			}
			if timed {
				in["transitionDuration"] = seconds
			}
		})
	}
	return cmd
}

func newTrimCmd(a *App) *cobra.Command {
	var from float64
	cmd, m := clipCmd(a, "edit", "trim <clip>", "Keep one part of a clip")
	cmd.Flags().Float64Var(&from, "start", 0, "Where to start, in seconds")
	m.num("end", "endTime", "Where to stop, in seconds (default: the end)")
	m.str("aspect-ratio", "aspectRatio", "Shape of the result, such as 16:9")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return m.runOnClips(cmd, args, func(in map[string]any, urls []string) {
			in["operation"], in["videoUrl"], in["startTime"] = "trim", urls[0], from
		})
	}
	return cmd
}

func newAddVoiceoverCmd(a *App) *cobra.Command {
	var replace bool
	cmd := &cobra.Command{Use: "voiceover <clip> <audio>", Short: "Put a voiceover on a clip", Args: cobra.ExactArgs(2)}
	m := newMaker(a, cmd, "edit")
	cmd.Flags().BoolVar(&replace, "replace-sound", false, "Drop the clip's own sound instead of lowering it")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		in, err := m.input(cmd.Context())
		if err != nil {
			return err
		}
		clip, err := parseMedia("video", args[0])
		if err != nil {
			return err
		}
		audio, err := parseMedia("audio", args[1])
		if err != nil {
			return err
		}
		return m.make(cmd, in, append(clip, audio...), func(in map[string]any, urls []string) {
			in["operation"], in["videoUrl"], in["audioUrl"], in["mixMode"] = "voiceover", urls[0], urls[1], "duck"
			if replace {
				in["mixMode"] = "replace"
			}
		})
	}
	return cmd
}

// NewVoiceoverCmd makes speech from a script.
func NewVoiceoverCmd(a *App) *cobra.Command {
	var sample string
	var consent bool
	cmd := &cobra.Command{Use: "voiceover", Short: "Turn a script into speech", Args: cobra.NoArgs}
	m := newMaker(a, cmd, "voiceover")
	m.str("script", "script", `What to say, or "-" to read it from stdin`)
	m.str("model", "engine", "Model ID from: mako models --kind voiceover")
	m.str("voice", "voice", "Voice, as listed with the model")
	m.num("exaggeration", "exaggeration", "How dramatic a cloned voice sounds")
	cmd.Flags().StringVar(&sample, "voice-sample", "", "Audio file or library key of a voice to clone")
	cmd.Flags().BoolVar(&consent, voiceFlag, false, "Say that "+voiceStatement)
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		ctx := cmd.Context()
		in, err := m.input(ctx)
		if err != nil {
			return err
		}
		if err = errors.Join(m.text(ctx, in, "script"), needText(in, "script", "script")); err != nil {
			return err
		}
		var files []media
		if sample != "" {
			if files, err = parseMedia("audio", sample); err != nil {
				return err
			}
		}
		if _, listed := in["voiceSampleUrl"]; sample != "" || listed {
			if err = needConsent(consent, voiceFlag, voiceStatement); err != nil {
				return err
			}
			in["voiceConsent"] = consent
		}
		return m.make(cmd, in, files, func(in map[string]any, urls []string) {
			if len(urls) > 0 {
				in["voiceSampleUrl"] = urls[0]
			}
		})
	}
	return cmd
}

// NewTalkCmd makes a character speak.
func NewTalkCmd(a *App) *cobra.Command {
	const statement = "you have permission to animate the person in this photo"
	var image string
	var consent bool
	cmd := &cobra.Command{Use: "talk", Short: "Make a character say something on video", Args: cobra.NoArgs}
	m := newMaker(a, cmd, "talking-character")
	m.str("quote", "quote", `What to say, or "-" to read it from stdin`)
	m.str("character", "characterId", "Character ID. It needs a voice: mako characters voice set")
	m.str("model", "engine", "Model ID from: mako models --kind talking-character")
	m.str("quality", "quality", "Quality, as listed with the model")
	m.num("exaggeration", "exaggeration", "How dramatic the voice sounds")
	m.boolean("captions", "captions", "Add captions")
	cmd.Flags().StringVar(&image, "image", "", "Picture of the character to animate: a file or library key")
	cmd.Flags().BoolVar(&consent, faceFlag, false, "Say that "+statement)
	_ = cmd.MarkFlagRequired("image")
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		ctx := cmd.Context()
		if err := needConsent(consent, faceFlag, statement); err != nil {
			return err
		}
		in, err := m.input(ctx)
		if err != nil {
			return err
		}
		if err = errors.Join(m.text(ctx, in, "quote"), needText(in, "quote", "quote"), needText(in, "characterId", "character")); err != nil {
			return err
		}
		files, err := parseMedia("image", image)
		if err != nil {
			return err
		}
		return m.make(cmd, in, files, func(in map[string]any, urls []string) {
			in["imageUrl"], in["faceConsent"] = urls[0], consent
		})
	}
	return cmd
}

func newSheetBuildCmd(a *App, k mako.EntityKind) *cobra.Command {
	var grid bool
	cmd := &cobra.Command{
		Use:   "build <id>",
		Short: "Build a reference sheet from the photos, to look at and approve",
		Args:  cobra.ExactArgs(1),
	}
	m := newMaker(a, cmd, "sheet")
	cmd.Flags().BoolVar(&grid, "grid", false, "Lay out the photos as they are instead of drawing a sheet with AI")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		in, err := m.input(cmd.Context())
		if err != nil {
			return err
		}
		in["entityType"], in["id"], in["mode"] = string(k), args[0], "ai"
		if grid {
			in["mode"] = "grid"
		}
		m.noFal = grid
		return m.make(cmd, in, nil, nil)
	}
	return cmd
}
