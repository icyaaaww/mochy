package app

import (
	envapp "github.com/mochyai/mochy/internal/environment/app"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/toolrt"
)

// GeneralDeps are the ports the general tools use. Images stores the images
// Read decodes and reads attachments back; CloudSpace serves Read, Write,
// Edit and Glob on space:/ references and is nil when the cloud space is not
// enabled; Conversation resolves attachment:/ references. Sessions, Worlds,
// and Resolve reach the conversation's background tasks (authorizing
// write_stdin against the caller's branch boundary when Resolve is set); Reads
// reports how far the model read a command, and Notices looks up a pending
// completion notice so an empty write_stdin on a just-ended session can return
// its pending completion notice; TaskStopper stops the tasks of contexts above
// tools that TaskStop reaches by the form of their id, and is nil when there
// are none; Clock times the shell tools.
type GeneralDeps struct {
	Images       ImageStore
	CloudSpace   CloudSpace
	Conversation ConversationImages
	Sessions     Sessions
	Reads        Reads
	Notices      Notices
	Worlds       Worlds
	Resolve      *envapp.ResolveWorld
	TaskStopper  toolrt.TaskStopper
	Clock        kernel.Clock
	MaxFileSize  int64
}

// GeneralTools returns the tools written once over execenv and cloud space:
// Read, Write, Delete, Edit, Glob, Grep, Copy, Move (plus FileInfo and
// FileDownloadLink when CloudSpace is enabled), the shell tools exec_command,
// write_stdin and TaskStop, and the todo list. main registers them with
// RegisterTools.
func GeneralTools(d GeneralDeps) []toolrt.Tool {
	tools := []toolrt.Tool{
		readFile(d.Images, d.CloudSpace, d.Conversation),
		writeFile(d.CloudSpace),
		deleteFile(d.CloudSpace),
		editFile(d.CloudSpace),
		globFiles(d.CloudSpace),
		treeTool(d.CloudSpace),
		grepFiles(d.Images, d.Conversation, d.CloudSpace),
		copyTool(d),
		moveTool(d.CloudSpace, d.Clock),
		updatePlan(),
		execCommand{reads: d.Reads, clock: d.Clock},
		writeStdin(d.Sessions, d.Worlds, d.Resolve, d.Notices, d.Clock),
		taskStop(d.Sessions, d.TaskStopper),
	}
	if d.CloudSpace != nil {
		tools = append(tools,
			fileInfoTool(d.CloudSpace),
			fileDownloadLinkTool(d.CloudSpace, d.Clock),
		)
	}
	return tools
}
