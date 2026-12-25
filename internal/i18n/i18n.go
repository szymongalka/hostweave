// SPDX-License-Identifier: AGPL-3.0-or-later

// Package i18n translates messages for the person reading them.
// The agent uses English everywhere; only the CLI, the installer, the TUI and the panel translate.
package i18n

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// The panel uses the same catalog.
//
//go:embed pl.json
var plJSON []byte

var polish = sync.OnceValue(func() map[string]string {
	var m map[string]string
	if err := json.Unmarshal(plJSON, &m); err != nil {
		panic(err)
	}
	return m
})

var enabled = strings.HasPrefix(locale(), "pl")

func locale() string {
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	return ""
}

// T formats a message in the reader's language.
func T(format string, args ...any) string {
	if enabled {
		if s, ok := polish()[format]; ok {
			format = s
		}
	}
	if len(args) == 0 {
		return format
	}
	return fmt.Sprintf(format, args...)
}

var verb = regexp.MustCompile(`%[.0-9]*[a-z]`)

type pattern struct {
	match  *regexp.Regexp
	polish string
}

// patterns recognize messages that were already formatted, most specific first.
var patterns = sync.OnceValue(func() []pattern {
	var keys []string
	for k := range polish() {
		if verb.MatchString(k) {
			keys = append(keys, k)
		}
	}
	slices.SortFunc(keys, func(a, b string) int {
		if d := len(verb.ReplaceAllString(b, "")) - len(verb.ReplaceAllString(a, "")); d != 0 {
			return d
		}
		return strings.Compare(a, b)
	})
	var out []pattern
	for _, k := range keys {
		var parts []string
		for _, p := range verb.Split(k, -1) {
			parts = append(parts, regexp.QuoteMeta(p))
		}
		out = append(out, pattern{regexp.MustCompile("(?s)^" + strings.Join(parts, "(.+?)") + "$"), polish()[k]})
	}
	return out
})

// Text translates a finished message, such as an error from the agent of another host.
func Text(s string) string {
	if !enabled || s == "" {
		return s
	}
	if t, ok := polish()[s]; ok {
		return t
	}
	for _, p := range patterns() {
		if m := p.match.FindStringSubmatch(s); m != nil {
			i := 0
			return verb.ReplaceAllStringFunc(p.polish, func(string) string {
				i++
				if strings.Contains(m[i], " ") { // a nested message; a single word is a name
					return Text(m[i])
				}
				return m[i]
			})
		}
	}
	for _, sep := range []string{"\n", "; ", ": "} {
		if a, b, ok := strings.Cut(s, sep); ok {
			return Text(a) + sep + Text(b)
		}
	}
	return s
}
