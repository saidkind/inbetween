package formats

import (
	_ "embed"
	"encoding/json"
	"path/filepath"
	"strings"
)

//go:embed media-formats.json
var formatJSON []byte
var formats struct {
	Video    map[string]string
	Subtitle map[string]string
}

func init() {
	if err := json.Unmarshal(formatJSON, &formats); err != nil {
		panic(err)
	}
}

func extension(name string) string {
	return strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
}

func Video(name string) string    { return formats.Video[extension(name)] }
func Subtitle(name string) string { return formats.Subtitle[extension(name)] }
