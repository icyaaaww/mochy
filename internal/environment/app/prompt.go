package app

import (
	"fmt"

	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	machinedomain "github.com/mochyai/mochy/internal/machine/domain"
)

// The mount approval's two answers. Only an explicit allow mounts; the
// timeout answers deny.
const (
	MountAllow = "允许"
	MountDeny  = "拒绝"
)

// machineLabel is how the user knows m: its name, plus the hostname when
// that adds something; a machine with neither shows by its ID.
func machineLabel(m machinedomain.StatusView) string {
	name := m.Name
	if name == "" {
		name = string(m.ID)
	}
	if h := m.Meta.Hostname; h != "" && h != name {
		name += "（" + h + "）"
	}
	return name
}

// mountPrompt is the fixed card asking to mount m. Only m's and current's
// stored names and hostnames are filled in, never anything from the model.
// When another machine is mounted (current), approval replaces it, as a
// branch mounts one at a time, and refusal keeps it.
func mountPrompt(m machinedomain.StatusView, current *machinedomain.StatusView) inboxdomain.ApprovalPrompt {
	allow := "Agent 可以在这台电脑上以你的身份运行命令、读写文件，直到你在输入框里卸载它"
	deny := "Agent 会继续在容器里工作"
	if current != nil && current.ID != m.ID {
		allow += "；本会话将不再能使用「" + machineLabel(*current) + "」"
		deny = "本会话仍使用「" + machineLabel(*current) + "」"
	}
	return inboxdomain.ApprovalPrompt{
		Question: fmt.Sprintf("是否允许本会话使用你的电脑「%s」？", machineLabel(m)),
		Detail:   "允许后，" + allow + "。拒绝后，" + deny + "。",
		Header:   "使用电脑",
		Options: []inboxdomain.Option{
			{Label: MountAllow, Description: allow},
			{Label: MountDeny, Description: deny},
		},
		Default: MountDeny,
	}
}
