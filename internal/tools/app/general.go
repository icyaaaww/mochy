package app

import (
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/toolrt"
)

// GeneralDeps are the ports the general tools use. Images stores the images
// Read decodes and reads attachments back; CloudSpace serves Read, Write,
// Edit and Glob on space:/ references and is nil when the cloud space is not
// enabled; Conversation resolves attachment:/ references. Sessions and Worlds
// reach the conversation's background tasks, Reads how far the model read a
// command; TaskStopper stops the tasks of contexts above tools that TaskStop
// reaches by the form of their id, and is nil when there are none; Clock
// times the shell tools.
type GeneralDeps struct {
	Images       ImageStore
	CloudSpace   CloudSpace
	Conversation ConversationImages
	Sessions     Sessions
	Reads        Reads
	Worlds       Worlds
	TaskStopper  toolrt.TaskStopper
	Clock        kernel.Clock
}

// GeneralTools returns the tools written once over execenv: Read, Write,
// Edit, Glob and Grep, the shell tools exec_command, write_stdin and
// TaskStop, and the todo list. main registers them with RegisterTools.
func GeneralTools(d GeneralDeps) []toolrt.Tool {
	return []toolrt.Tool{
		readFile(d.Images, d.CloudSpace, d.Conversation), writeFile(d.CloudSpace), editFile(d.CloudSpace), globFiles(d.CloudSpace), grepFiles(), todoWrite(),
		execCommand{reads: d.Reads, clock: d.Clock}, writeStdin(d.Sessions, d.Worlds, d.Clock), taskStop(d.Sessions, d.TaskStopper),
	}
}
