// Package assets embeds the static files that are compiled into the
// application binaries.
package assets

import "embed"

// UI contains the management interface served by the desktop backend.
//
//go:embed ui/index.html ui/app.js ui/styles.css
var UI embed.FS

// Translate contains the browser-side translation bridge served by the local
// HTTPS adapter.
//
//go:embed translate_assets/element.js translate_assets/js/element/main.js translate_assets/css/translateelement.css
var Translate embed.FS
