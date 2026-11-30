package webui

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/webui/frontend"
)

const reportFileParam = "file"

var routes struct {
	Pages struct {
		Checks string `json:"checks"`
		Run    string `json:"run"`
		Report string `json:"report"`
		Server string `json:"server"`
	} `json:"pages"`
	API struct {
		Prefix string `json:"prefix"`
		Socket string `json:"socket"`
		Report string `json:"report"`
	} `json:"api"`
}

func init() {
	if err := json.Unmarshal(frontend.RoutesJSON, &routes); err != nil {
		panic(fmt.Sprintf("webui: invalid embedded routes.json: %v", err))
	}
	if slices.Contains([]string{
		routes.Pages.Checks, routes.Pages.Run, routes.Pages.Report, routes.Pages.Server,
		routes.API.Prefix, routes.API.Report,
	}, "") || !strings.Contains(routes.API.Report, "{"+reportFileParam+"}") {
		panic("webui: incomplete embedded routes.json")
	}
}

func socketPath() string { return routes.API.Prefix + routes.API.Socket }
func reportPath() string { return routes.API.Prefix + routes.API.Report }

func isBrowserDeepLink(path string) bool {
	return slices.Contains([]string{routes.Pages.Run, routes.Pages.Report, routes.Pages.Server}, path)
}
