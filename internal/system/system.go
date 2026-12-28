// SPDX-License-Identifier: AGPL-3.0-or-later

// Package system runs commands and stores files durably on the host.
package system

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

func RunIn(d time.Duration, stdin, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	c := exec.CommandContext(ctx, name, args...)
	c.WaitDelay = 2 * time.Second
	c.Stdin = strings.NewReader(stdin)
	c.Env = append(os.Environ(), "LC_ALL=C", "INCUS_CONF="+StateDir+"/incus")
	var out, serr bytes.Buffer
	c.Stdout, c.Stderr = &out, &serr
	if err := c.Run(); err != nil {
		msg := strings.TrimSpace(serr.String())
		if ctx.Err() != nil {
			msg = strings.TrimSuffix(fmt.Sprintf("no answer within %s: %s", d, msg), ": ")
		} else if msg == "" {
			msg = err.Error()
		}
		return out.String(), fmt.Errorf("%s: %s", name, msg)
	}
	return out.String(), nil
}

func Run(name string, args ...string) (string, error) {
	return RunIn(15*time.Second, "", name, args...)
}

// Join is errors.Join in a fixed order, for errors collected in a loop over a map: a message that lasts must not
// change, because every change of it is logged and sent to the other hosts.
func Join(errs []error) error {
	errs = slices.DeleteFunc(errs, func(e error) bool { return e == nil })
	slices.SortStableFunc(errs, func(a, b error) int { return strings.Compare(a.Error(), b.Error()) })
	return errors.Join(errs...)
}

func LinkExists(name string) bool { _, err := os.Stat("/sys/class/net/" + name); return err == nil }

func Sysctl(key, val string) error {
	path := "/proc/sys/" + strings.ReplaceAll(key, ".", "/")
	if cur, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(cur)) == val {
		return nil
	}
	return os.WriteFile(path, []byte(val), 0o644)
}
