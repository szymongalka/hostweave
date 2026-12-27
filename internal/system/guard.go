// SPDX-License-Identifier: AGPL-3.0-or-later

package system

import (
	"fmt"
	"runtime"
	"strings"
)

// Guard turns a panic in f into an error, so that a bug in one part does not stop the network.
func Guard(f func() error) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("internal error, please report it: %v (%s)", p, panicked())
		}
	}()
	return f()
}

// panicked returns the place in this program where the panic began.
func panicked() string {
	pcs := make([]uintptr, 32)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(3, pcs)])
	for {
		f, more := frames.Next()
		if strings.HasPrefix(f.Function, "hostweave/") {
			return fmt.Sprintf("%s:%d", f.Function, f.Line)
		}
		if !more {
			return "unknown place"
		}
	}
}
