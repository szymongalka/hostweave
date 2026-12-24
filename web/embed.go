// SPDX-License-Identifier: AGPL-3.0-or-later

// Package web embeds the built panel in the program.
package web

import (
	"embed"
)

// The pattern covers web/dist, or only web/index.html when the panel is not built, so go build always works.
//
//go:embed all:[di]*
var Files embed.FS
