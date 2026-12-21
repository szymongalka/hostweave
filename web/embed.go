// SPDX-License-Identifier: AGPL-3.0-or-later

// Package web dołącza zbudowany panel do programu.
package web

import (
	"embed"
)

// Wzorzec obejmuje web/dist, a bez zbudowanego panelu samo web/index.html, więc go build zawsze działa.
//
//go:embed all:[di]*
var Files embed.FS
