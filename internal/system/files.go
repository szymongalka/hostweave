// SPDX-License-Identifier: AGPL-3.0-or-later

package system

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Wszystkie pliki są w jednym katalogu, a system ma do nich tylko linki.
const Root = "/opt/hostweave"

var StateDir = Root + "/data"

func WriteJSON(name string, v any) error {
	data, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	return WriteFile(filepath.Join(StateDir, name), data, 0o600)
}

// Link wskazuje target pod ścieżką path i zastępuje to, co tam było.
func Link(target, path string) error {
	if cur, err := os.Readlink(path); err == nil && cur == target {
		return nil
	}
	next := path + ".nowy"
	_ = os.Remove(next)
	if err := os.Symlink(target, next); err != nil {
		return err
	}
	return os.Rename(next, path)
}

func Exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func ReadJSON(name string, v any) error {
	data, err := os.ReadFile(filepath.Join(StateDir, name))
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// WriteFile zapisuje atomowo, żeby przerwa w zasilaniu nie zostawiła połowy pliku.
func WriteFile(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(mode); err == nil {
		if _, err = f.Write(data); err == nil {
			err = f.Sync()
		}
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync() // bez tego po utracie zasilania mogłaby wrócić stara wersja
}
