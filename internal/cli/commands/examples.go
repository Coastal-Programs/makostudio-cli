package commands

import (
	"strings"

	"github.com/spf13/cobra"
)

// examples are shown by --help and mako commands. A test runs each one through the
// real flags, so they can't go out of date.
var examples = map[string]string{
	"mako auth login":    `mako auth login`,
	"mako auth use":      `mako auth use "My workspace"`,
	"mako doctor":        `mako doctor -o table`,
	"mako skill install": "mako skill install\nmako skill install --agent codex",
	"mako commands":      `mako commands`,
	"mako jobs list":     `mako jobs list --limit 5 -o table`,
	"mako jobs resume":   "mako jobs resume\nmako jobs resume <run> --out ./results",
	"mako jobs wait": `mako jobs wait <id> --out ./results
mako jobs wait <id> <id> <id> --out ./results`,
	"mako models": `mako models --kind image -o table
mako models <id>`,

	"mako image": `mako image --model <model> --prompt "a mug on a table" --dry-run
mako image --model <model> --prompt "a mug on a table" --count 2 --yes --out ./mugs
mako image --model <model> --prompt "the same mug, in a kitchen" --image ./mug.png --aspect-ratio 16:9`,
	"mako video": `mako video --model <model> --prompt "steam rises from a mug" --dry-run
mako video --model <model> --prompt "steam rises" --start-image ./mug.png --duration 5 --yes --no-wait
mako video --model <model> --prompt "she waves" --character <id> --out ./clips`,
	"mako video captions":       `mako video captions ./clip.mp4 --language en --keyterm Mako --out .`,
	"mako video swap":           `mako video swap ./clip.mp4 --model <model> --character <id> --confirm-face-rights`,
	"mako video upgrade":        `mako video upgrade video:<id> --out .`,
	"mako video last-frame":     `mako video last-frame video:<id>`,
	"mako video edit join":      `mako video edit join ./one.mp4 ./two.mp4 --transition crossfade --out .`,
	"mako video edit trim":      `mako video edit trim ./clip.mp4 --start 1.5 --end 4 --out .`,
	"mako video edit voiceover": `mako video edit voiceover ./clip.mp4 ./voice.mp3 --replace-sound --out .`,
	"mako voiceover": `mako voiceover --script "Good morning" --voice <voice> --out .
mako voiceover --script - --voice-sample ./me.mp3 --confirm-voice-rights < script.txt`,
	"mako talk": `mako talk --character <id> --quote "Hi there" --image ./sam.png --confirm-face-rights`,

	"mako workflows export": `mako workflows export <id> > workflow.json`,
	"mako workflows import": `mako workflows import workflow.json --name "Mug ads"`,
	"mako workflows update": `mako workflows update <id> --name "Mug ads"
mako workflows update <id> --file workflow.json`,
	"mako workflows run": `mako workflows run <id> --dry-run
mako workflows run <id> --draft --yes --out ./results`,
	"mako workflows resume": `mako workflows resume <id> --out ./results`,

	"mako assets list":     `mako assets list --kind video --search "beach" --limit 10`,
	"mako assets download": `mako assets download image:<id> video:<id> --out ./files`,
	"mako assets upload":   `mako assets upload ./photo.png ./clip.mp4`,
	"mako assets delete":   `mako assets delete image:<id>`,
	"mako assets restore":  `mako assets restore image:<id>`,

	"mako characters create":    `mako characters create --name Sam --photo ./sam.png --photo ./sam2.png --confirm-face-rights`,
	"mako characters update":    `mako characters update <id> --add-photo ./sam3.png --confirm-face-rights`,
	"mako characters voice set": `mako characters voice set <id> ./sam.mp3 --confirm-voice-rights`,
	"mako products create":      `mako products create --name "Blue mug" --photo ./mug.png`,
	"mako products update":      `mako products update <id> --name "Blue mug" --add-photo ./mug2.png`,
	"mako products preview":     `mako products preview https://example.com/mug`,
	"mako products import":      `mako products import https://example.com/mug --confirm-product-rights`,

	"mako characters sheet edit": `mako characters sheet edit <id> --details "Blue handle, white rim"`,

	"mako prompts list":    `mako prompts list --limit 20`,
	"mako prompts improve": `mako prompts improve "a mug on a table" --model <model>`,
	"mako prompts create":  `mako prompts create --title "Mug" --prompt "a mug on a table" --image ./mug.png`,
	"mako prompts rename":  `mako prompts rename <id> "Blue mug"`,
	"mako quotes create": `mako quotes create "Good morning" "Good night"
mako quotes create - < quotes.txt`,
	"mako quotes update": `mako quotes update <id> "Good evening"`,
}

// AddExamples gives cmd its examples. Characters and products share the commands
// that work the same for both, and so their examples.
func AddExamples(cmd *cobra.Command) {
	path := cmd.CommandPath()
	text := examples[path]
	if rest, ok := strings.CutPrefix(path, "mako products "); ok && text == "" {
		text = strings.ReplaceAll(examples["mako characters "+rest], "mako characters ", "mako products ")
	}
	if _, takes, _ := strings.Cut(cmd.Use, " "); text == "" && strings.TrimSuffix(takes, "...") == "<id>" {
		text = path + " <id>"
	}
	if text != "" {
		cmd.Example = "  " + strings.ReplaceAll(text, "\n", "\n  ")
	}
}
