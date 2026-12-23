// Package dashboard contains the static dashboard files built into Jhon.
package dashboard

import "embed"

//go:embed dist/index.html app.css app.js
var assets embed.FS

// ReadFile reads a compiled-in dashboard asset by its logical name.
func ReadFile(name string) ([]byte, error) {
	if name == "index.html" {
		name = "dist/index.html"
	}
	return assets.ReadFile(name)
}
