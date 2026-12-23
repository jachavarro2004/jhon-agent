package dashboard

import (
	"fmt"
	"strings"

	dashboardassets "github.com/jachavarro2004/jhon-agent/dashboard"
	"github.com/jachavarro2004/jhon-agent/engine/internal/entry/palette"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/jscompat"
)

// EmbeddedPage is the self-contained audit HTML for one session. It inlines
// the compiled-in stylesheet and script, the current palette, and the session
// and report as JSON, so the browser needs no server.
func EmbeddedPage(session, report any) (string, error) {
	return page(dashboardassets.ReadFile, session, report)
}

// Page inlines assets from a directory to render a self-contained audit page.
func Page(assets string, session, report any) (string, error) {
	return page(directoryAssets(assets), session, report)
}

func page(readFile readAsset, session, report any) (string, error) {
	read := func(name string) (string, error) {
		b, err := readFile(name)
		if err != nil {
			return "", fmt.Errorf("the dashboard component is missing: %s; run `jhon sync`", name)
		}
		return string(b), nil
	}
	index, err := read("index.html")
	if err != nil {
		return "", err
	}
	css, err := read("app.css")
	if err != nil {
		return "", err
	}
	script, err := read("app.js")
	if err != nil {
		return "", err
	}
	for _, r := range [][2]string{
		{`<link rel="stylesheet" href="app.css">`, "<style>" + css + "</style>"},
		{`<link rel="stylesheet" href="palette.css">`, "<style>" + paletteCSS() + "</style>"},
		{`<script type="module" src="app.js"></script>`, `<script type="application/json" id="session">` + embed(session) + "</script>\n" +
			`<script type="application/json" id="report">` + embed(report) + "</script>\n" +
			"<script type=\"module\">" + strings.ReplaceAll(script, "</script", `<\/script`) + "</script>"},
	} {
		if strings.Count(index, r[0]) != 1 {
			return "", fmt.Errorf("the dashboard component's index.html does not hold %s once", r[0])
		}
		index = strings.Replace(index, r[0], r[1], 1)
	}
	return index, nil
}

// embed is JSON safe inside a script element: `<` is escaped so no text can close it.
func embed(v any) string {
	return strings.ReplaceAll(jscompat.StringifyValueCompact(toValue(v)), "<", "\\u003c")
}

// paletteCSS is rose ink's :root now (internal/entry/palette), read on every page
// and request so the dashboard follows the wallpaper when the settings
// follow the desktop palette; then the two roles design/system.md gives
// section headers (accentSoft) and overlay frames (frameSoft).
func paletteCSS() string {
	p, _ := palette.Current()
	return palette.CSS(p) + ":root{--accent-soft:" + palette.AccentSoft(p) + ";--frame-soft:" + palette.FrameSoft(p) + ";}\n"
}
