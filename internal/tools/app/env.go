package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	einotool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/agui"
	envapp "github.com/mochyai/mochy/internal/environment/app"
	envdomain "github.com/mochyai/mochy/internal/environment/domain"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
)

// The agent-facing values of an environment's kind and of a machine's meta.
const (
	kindUserMachine = "user_machine"
	metaMounted     = "mounted"
	metaMount       = "mount"
	mountPrompt     = "prompt"
)

// kindContainer is the agent-facing kind of a sandbox world.
const kindContainer = "container"

// EnvDeps are the environment use cases the environment tools call;
// Sandboxes is nil when the deployment runs no sandbox.
type EnvDeps struct {
	Use       *envapp.UseMachine
	List      *envapp.ListMachines
	Sandboxes *envapp.Sandboxes
}

// EnvTools returns use_environment and query_environments, in the shell
// group as the old runner group held them.
func EnvTools(d EnvDeps) []toolrt.Tool {
	return []toolrt.Tool{useEnvironment(d.Use, d.Sandboxes), queryEnvironments(d.List, d.Sandboxes)}
}

// containerInfo is a sandbox world as the model reads it, the old
// container info.
func containerInfo(v envapp.SandboxView) environmentInfo {
	var meta map[string]string
	if v.Image != "" {
		meta = map[string]string{"image": v.Image}
	}
	return environmentInfo{ID: v.ID, Kind: kindContainer, WorkDir: v.WorkDir, Meta: meta}
}

// useResultText is the use_environment result for info.
func useResultText(info environmentInfo) string {
	return jsonText(struct {
		EnvironmentID string          `json:"environment_id"`
		Info          environmentInfo `json:"info"`
	}{info.ID, info})
}

// envTool is a tool that either answers or parks on a question.
type envTool struct {
	info   *schema.ToolInfo
	traits tool.Traits
	run    func(ctx context.Context, sc toolrt.Scope, args string) (envOut, error)
}

// envOut is an environment tool's text, or the question it parks on, and
// the events the run shows with its result.
type envOut struct {
	text   string
	ask    *tool.Deferred
	events []agui.Event
}

func (t envTool) Info(context.Context) (*schema.ToolInfo, error) { return t.info, nil }
func (t envTool) Traits() tool.Traits                            { return t.traits }

// InvokableRun runs only with a Scope; a parked call's text is empty, as
// the loop rebuilds the messages from history.
func (t envTool) InvokableRun(ctx context.Context, args string, opts ...einotool.Option) (string, error) {
	sc, ok := toolrt.ScopeOf(opts...)
	if !ok {
		return "", errNoScope
	}
	out, err := t.run(ctx, sc, args)
	return out.text, err
}

var _ einotool.InvokableTool = envTool{}

// execute is Catalog.run for an envTool.
func (t envTool) execute(ctx context.Context, sc toolrt.Scope, args string) (toolrt.Outcome, error) {
	out, err := t.run(ctx, sc, args)
	switch {
	case err != nil:
		return settle(ctx, err)
	case out.ask != nil:
		return toolrt.Outcome{Deferred: out.ask}, nil
	}
	o := textOutcome(out.text)
	o.Events = out.events
	return o, nil
}

// environmentInfo is one environment as the model reads it, the old shape.
type environmentInfo struct {
	ID      string
	Kind    string
	WorkDir string
	Meta    map[string]string
}

// machineDetail is a machine as use_environment shows it (old
// infoFromDetail): its platform, and while it is online the work dir and
// shell its client reported.
func machineDetail(v envapp.MachineView) environmentInfo {
	s := v.Status
	meta := map[string]string{}
	facts := map[string]string{"name": s.Name, "os": s.Capabilities.OS, "arch": s.Capabilities.Arch, "hostname": s.Meta.Hostname}
	workDir := ""
	if v.Online() {
		facts["shell"], workDir = s.Meta.Shell, s.Meta.WorkDir
	}
	for k, val := range facts {
		if val != "" {
			meta[k] = val
		}
	}
	return environmentInfo{ID: string(s.ID), Kind: kindUserMachine, WorkDir: workDir, Meta: meta}
}

// machineInfo is a machine as query_environments lists it (old
// machineInfo and describeMachineAccess): its detail, whether it is
// online, whether this conversation mounts it and how to get it if not.
func machineInfo(v envapp.MachineView) environmentInfo {
	info := machineDetail(v)
	info.Meta[metaMounted], info.Meta[metaMount], info.Meta["status"] = fmt.Sprint(v.Mounted), mountPrompt, "offline"
	if v.Online() {
		info.Meta["status"] = "online"
	}
	if !v.Mounted {
		info.Meta["access"] = "not mounted: use_environment asks the user first"
	}
	return info
}

// useEnvironment switches the branch's active environment or creates a new
// sandbox container when environment_id is omitted. Creating a container is
// not replay-safe because a replay spins up another container, so it is not
// idempotent.
func useEnvironment(u *envapp.UseMachine, sb *envapp.Sandboxes) envTool {
	return envTool{
		info: info("use_environment",
			"Switch to a different environment or create an additional one. NOT necessary before first operation — the first operation auto-creates a default environment. Use this only when you need to switch (provide environment_id) or explicitly spin up an extra container (omit environment_id). Environments with kind=user_machine are the user's own computer and cannot be created here; switching to one this conversation has not mounted first asks the user for permission, and fails if they decline or the machine is offline.",
			map[string]*schema.ParameterInfo{
				"environment_id": str("environment ID to switch to; omit to create a new environment"),
			}),
		traits: tool.Traits{Idempotent: tool.No, Yieldable: tool.No, Group: GroupShell, Defers: tool.DeferQuestion},
		run: func(ctx context.Context, sc toolrt.Scope, args string) (envOut, error) {
			var in struct {
				EnvironmentID string `json:"environment_id"`
			}
			if err := decode(args, &in); err != nil {
				return envOut{}, err
			}
			p := kernel.Principal{Owner: sc.Owner}
			if in.EnvironmentID == "" {
				if sb == nil {
					return envOut{}, envapp.ErrNoSandbox
				}
				v, err := sb.Create(ctx, p, sc.Branch)
				if err != nil {
					return envOut{}, err
				}
				return envOut{text: useResultText(containerInfo(v))}, nil
			}
			out, err := u.Do(ctx, envapp.UseCall{Principal: p, Branch: sc.Branch,
				Run: sc.Run, Pos: sc.Pos, Machine: kernel.MachineID(in.EnvironmentID)})
			if errors.Is(err, envapp.ErrUnknownEnvironment) && sb != nil {
				v, err := sb.Switch(ctx, p, sc.Branch, in.EnvironmentID)
				if err != nil {
					return envOut{}, err
				}
				return envOut{text: useResultText(containerInfo(v))}, nil
			}
			if err != nil {
				return envOut{}, err
			}
			if out.Ask != nil {
				d, err := inboxapp.QuestionDeferred(sc.Exec, sc.Pos, *out.Ask)
				return envOut{ask: &d}, err
			}
			return useResult(out)
		},
	}
}

// useResult is the result of a switch to out's machine; one this call's
// approval mounted tells the client, as the old run's machine_mount did.
func useResult(out envapp.UseOutcome) (envOut, error) {
	info := machineDetail(out.Focused)
	res := envOut{text: useResultText(info)}
	if out.Mounted {
		ev, err := agui.NewCustom(agui.MachineMountName, agui.MachineMount{MachineID: info.ID})
		if err != nil {
			return envOut{}, err
		}
		res.events = []agui.Event{ev}
	}
	return res, nil
}

func queryEnvironments(l *envapp.ListMachines, sb *envapp.Sandboxes) fn {
	return fn{
		info: info("query_environments",
			"Query environments. By default shows environments from the current session only. Use scope=all to see all your environments across sessions. Supports optional environment_id for single lookup. Each result has a Kind: container (disposable sandbox) or user_machine (the user's real computer; meta.mounted says whether this conversation has mounted it, and meta.access says how to get one that is not mounted).",
			map[string]*schema.ParameterInfo{
				"environment_id": str("specific environment ID to inspect"),
				"scope":          str("visibility scope: session (default) shows current session environments only; all shows all user environments"),
			}),
		traits: pure(GroupShell, tool.Needs{}),
		run: func(ctx context.Context, sc toolrt.Scope, args string) (string, error) {
			var in struct {
				EnvironmentID string `json:"environment_id"`
				Scope         string `json:"scope"`
			}
			if err := decode(args, &in); err != nil {
				return "", err
			}
			p := kernel.Principal{Owner: sc.Owner}
			var infos []environmentInfo
			switch {
			case in.EnvironmentID != "":
				info, err := queryOne(ctx, l, sb, p, sc.Branch, in.EnvironmentID)
				if err != nil {
					return "", err
				}
				infos = []environmentInfo{info}
			case in.Scope != "" && in.Scope != "session" && in.Scope != "all":
				return "", fmt.Errorf("invalid scope: %q (use 'session' or 'all')", in.Scope)
			default:
				if sb != nil {
					vs, err := sb.List(ctx, p, sc.Branch, in.Scope == "all")
					if err != nil {
						return "", err
					}
					for _, v := range vs {
						infos = append(infos, containerInfo(v))
					}
				}
				views, err := l.Do(ctx, p, sc.Branch)
				if err != nil {
					return "", err
				}
				for _, v := range views {
					infos = append(infos, machineInfo(v))
				}
			}
			if infos == nil {
				infos = []environmentInfo{}
			}
			return jsonText(struct {
				Environments []environmentInfo `json:"environments"`
				Count        int               `json:"count"`
			}{infos, len(infos)}), nil
		},
	}
}

// queryOne is the environment id: one of the caller's machines, else a
// sandbox world.
func queryOne(ctx context.Context, l *envapp.ListMachines, sb *envapp.Sandboxes, p kernel.Principal, b kernel.BranchID, id string) (environmentInfo, error) {
	v, err := l.Get(ctx, p, b, kernel.MachineID(id))
	if errors.Is(err, envapp.ErrUnknownEnvironment) && sb != nil {
		c, err := sb.Get(ctx, p, b, id)
		return containerInfo(c), err
	}
	return machineInfo(v), err
}

// envErrorText is the model-facing text of an environment error, empty
// for any other error. The wording lives here, at the model boundary.
func envErrorText(err error) string {
	var (
		offline   *envapp.ErrMachineOffline
		unmounted *envdomain.ErrMachineUnmounted
	)
	switch {
	case errors.As(err, &offline):
		return fmt.Sprintf("user machine %q (%s) is offline: ask the user to start `mochy run` on it, or switch to a container",
			offline.Name, offline.Machine)
	case errors.As(err, &unmounted):
		return fmt.Sprintf("user machine %q was unmounted from this conversation by the user; use use_environment to switch to another environment",
			unmounted.Machine)
	case errors.Is(err, envapp.ErrUnknownEnvironment):
		return "environment not found: use query_environments to list the environments you can use"
	case errors.Is(err, envapp.ErrMountRefused):
		return "the user did not allow this conversation to use that computer; stay where you are or ask the user"
	}
	return ""
}

// jsonText is v as the result text; v holds only strings and ints.
func jsonText(v any) string {
	b, _ := json.Marshal(v) // plain values, always marshals
	return string(b)
}
