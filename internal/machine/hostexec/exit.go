//go:build darwin || linux || windows

package hostexec

import "os"

// exitOf reads the raw exit fact: a signal death has Code -1 and the
// signal's name without "SIG".
func exitOf(st *os.ProcessState) Exit {
	if st == nil {
		return Exit{Lost: true}
	}
	if sig, ok := signalOf(st); ok {
		return Exit{Code: -1, Signal: sig}
	}
	return Exit{Code: st.ExitCode()}
}
