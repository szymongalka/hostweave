// SPDX-License-Identifier: AGPL-3.0-or-later

package system

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
)

// All files live in one directory; the system only has links to them.
const Root = "/opt/hostweave"

var StateDir = Root + "/data"

func WriteJSON(name string, v any) error {
	data, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	return WriteFile(filepath.Join(StateDir, name), data, 0o600)
}

// Link makes path point to target and replaces what was there.
func Link(target, path string) error {
	if cur, err := os.Readlink(path); err == nil && cur == target {
		return nil
	}
	next := path + ".new"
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

// WriteFile is atomic, so a power loss cannot leave half a file.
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
	return dir.Sync() // without this the old version could come back after a power loss
}

// WritePrivate creates a file with a key, readable only by its owner. It never overwrites.
// Under sudo the owner is the user who called it, because that user will copy the file to a device.
func WritePrivate(path string, data []byte) error {
	uid, gid := -1, -1 // no change
	if os.Geteuid() == 0 {
		u, e1 := strconv.Atoi(os.Getenv("SUDO_UID"))
		g, e2 := strconv.Atoi(os.Getenv("SUDO_GID"))
		if e1 == nil && e2 == nil {
			uid, gid = u, g
		}
	}
	var made []string
	for d := filepath.Dir(path); !Exists(d); d = filepath.Dir(d) {
		made = append(made, d)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	for _, d := range made {
		if err := os.Lchown(d, uid, gid); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Chown(uid, gid), f.Close()); err != nil {
		_ = os.Remove(path)
	}
	return err
}
