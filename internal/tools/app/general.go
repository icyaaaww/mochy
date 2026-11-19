package app

import (
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/toolrt"
)

// GeneralDeps are the ports the general tools use. Files may be nil, and
// then files:// paths are refused. Sessions and Worlds reach the
// conversation's background tasks, Reads how far the model read a
// command; Clock times the shell tools.
type GeneralDeps struct {
	Files    Files
	Sessions Sessions
	Reads    Reads
	Worlds   Worlds
	Clock    kernel.Clock
}

// GeneralTools returns the tools written once over execenv: Read, Write,
// Edit, Glob and Grep, the shell tools exec_command, write_stdin and
// TaskStop, and the todo list. main registers them with RegisterTools.
func GeneralTools(d GeneralDeps) []toolrt.Tool {
	return []toolrt.Tool{
		readFile(d.Files), writeFile(), editFile(), globFiles(), grepFiles(), todoWrite(),
		execCommand{reads: d.Reads, clock: d.Clock}, writeStdin(d.Sessions, d.Worlds, d.Clock), taskStop(d.Sessions),
	}
}
