// Package skills holds the agent skill that ships inside mako.
package skills

import (
	"embed"
	"io/fs"
)

// Name is the skill's folder. Some agents choose skills by name alone, so it says what
// the skill is for.
const Name = "mako-studio-image-video-audio"

//go:embed mako-studio-image-video-audio
var files embed.FS

// Files are the skill's files, from its own folder.
func Files() fs.FS {
	sub, err := fs.Sub(files, Name)
	if err != nil {
		panic(err) // only for a malformed name
	}
	return sub
}
