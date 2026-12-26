package designmemory

import (
	"embed"
	"io/fs"
)

// builtinData embeds the reviewed curated library. Only real, reviewed,
// sanitized records may be placed under data/dm_*; synthetic test fixtures are
// deliberately not embedded here.
//
//go:embed data
var builtinData embed.FS

// BuiltinData returns the read-only embedded curated library filesystem rooted
// at data/. It contains README.md until real reviewed records are promoted.
func BuiltinData() fs.FS {
	sub, err := fs.Sub(builtinData, "data")
	if err != nil {
		panic(err)
	}
	return sub
}
