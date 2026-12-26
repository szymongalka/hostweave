// SPDX-License-Identifier: AGPL-3.0-or-later

package i18n

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// used collects the messages that people can see.
func used(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	calls := []string{"i18n.T", "errors.New", "fmt.Errorf"}
	jsText := regexp.MustCompile(`\bt\(\s*("(?:[^"\\]|\\.)*")`)
	for _, dir := range []string{"../../cmd", "..", "../../web/src"} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || strings.HasSuffix(path, "_test.go") {
				return err
			}
			if strings.HasSuffix(path, ".tsx") || strings.HasSuffix(path, ".ts") {
				b, err := os.ReadFile(path)
				for _, m := range jsText.FindAllStringSubmatch(string(b), -1) {
					if s, e := strconv.Unquote(m[1]); e == nil {
						out[s] = path
					}
				}
				return err
			}
			if !strings.HasSuffix(path, ".go") {
				return nil
			}
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			consts := map[string]string{}
			ast.Inspect(f, func(n ast.Node) bool {
				if v, ok := n.(*ast.ValueSpec); ok && len(v.Values) == 1 {
					if l, ok := v.Values[0].(*ast.BasicLit); ok && l.Kind == token.STRING {
						consts[v.Names[0].Name], _ = strconv.Unquote(l.Value)
					}
				}
				c, ok := n.(*ast.CallExpr)
				if !ok || len(c.Args) == 0 {
					return true
				}
				sel, ok := c.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				pkg, ok := sel.X.(*ast.Ident)
				if !ok || !slices.Contains(calls, pkg.Name+"."+sel.Sel.Name) {
					return true
				}
				switch a := c.Args[0].(type) {
				case *ast.BasicLit:
					s, _ := strconv.Unquote(a.Value)
					out[s] = fset.Position(a.Pos()).String()
				case *ast.Ident:
					if s := consts[a.Name]; s != "" {
						out[s] = fset.Position(a.Pos()).String()
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func TestPolishIsComplete(t *testing.T) {
	letters := regexp.MustCompile(`[a-zA-Z]{2}`)
	for s, where := range used(t) {
		if _, ok := polish()[s]; !ok && letters.MatchString(verb.ReplaceAllString(s, "")) {
			t.Errorf("%s: no Polish text for %q", where, s)
		}
	}
	for en, pl := range polish() {
		if !slices.Equal(verb.FindAllString(strings.ReplaceAll(en, "%w", "%s"), -1), verb.FindAllString(strings.ReplaceAll(pl, "%w", "%s"), -1)) {
			t.Errorf("different placeholders: %q and %q", en, pl)
		}
	}
}

func TestText(t *testing.T) {
	old := enabled
	enabled = true
	t.Cleanup(func() { enabled = old })
	for en, pl := range map[string]string{
		"no such host: waw":                 "nie ma hosta waw",
		"network net0: no such host: waw":   "sieć net0: nie ma hosta waw",
		"something nobody has translated":   "something nobody has translated",
		"addresses: v1: no such host: x; y": "adresy: v1: nie ma hosta x; y",
		"no such host: network":             "nie ma hosta network",
		"db → krk: error: the move was interrupted, the instance runs on the old host again (delete an unfinished copy on the new one, if there is any)": "db → krk: błąd: przenoszenie zostało przerwane, instancja znów działa na starym hoście (usuń niedokończoną kopię na nowym, jeśli tam jest)",
	} {
		if got := Text(en); got != pl {
			t.Errorf("%q: got %q, want %q", en, got, pl)
		}
	}
}
