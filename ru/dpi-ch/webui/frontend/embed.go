// Package frontend serves the built Vue application from the dpi-ch binary.
package frontend

import (
	"embed"
	"fmt"
	"io/fs"
)

//go:generate npm ci
//go:generate npm run build

//go:embed dist*
var assets embed.FS

//go:embed routes.json
var RoutesJSON []byte

func Assets() (fs.FS, error) {
	if _, err := fs.Stat(assets, "dist/index.html"); err != nil {
		return nil, fmt.Errorf("web assets are missing; run go generate ./webui/frontend before building")
	}
	return fs.Sub(assets, "dist")
}
