// Package prompts embeds the versioned prompt templates.
package prompts

import "embed"

//go:embed *.tmpl
var FS embed.FS
