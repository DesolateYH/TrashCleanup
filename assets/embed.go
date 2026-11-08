package assets

import "embed"

//go:embed rules/*.json
var Rules embed.FS
