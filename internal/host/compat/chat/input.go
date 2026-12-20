package chat

import (
	"encoding/json"
	"strings"

	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
)

// runAgentInput is the old POST /v1/chat body (old internal/api/dto.go).
// tools, context, state and the client executor fields are read by nothing
// natively yet. machineId mounts (omitted keeps the mount, "" unmounts) with
// the run the request admits.
type runAgentInput struct {
	ThreadID              string             `json:"threadId"`
	SessionID             string             `json:"sessionId"`
	RunID                 string             `json:"runId"`
	Messages              []kit.InputMessage `json:"messages"`
	ForwardedProps        map[string]any     `json:"forwardedProps"`
	BranchParentMessageID *int64             `json:"branchParentMessageId"`
	BranchFromRoot        bool               `json:"branchFromRoot"`
	Regenerate            bool               `json:"regenerate"`
	Continue              bool               `json:"continue"`
	SwitchChannel         bool               `json:"switchChannel"`
	Channel               string             `json:"channel"`
	MachineID             *string            `json:"machineId"`
	EnvPolicy             string             `json:"env_policy"`
	LockEnv               *bool              `json:"lock_env,omitempty"`
}

// request is a decoded chat body. switchChannel and channel say where a
// continue starts: past its channel, or on channel's (a client key).
type request struct {
	thread, session string
	runID           string
	key             rundomain.AdmitKey
	cont            bool
	switchChannel   bool
	channel         string
	// regenerate reruns the branch at parent (nil: its last visible user
	// message) without the message; parent forks a send below that
	// message No, fromRoot before the tree's first one.
	regenerate bool
	parent     *int64
	fromRoot   bool
	message    *msg.Message
	// sent is message as the client sent it, before decode stored its
	// images; nil when it has none.
	sent *msg.Message
	// images is the user's message with an image part, before decode
	// stores its images and turns it into message.
	images      *kit.Content
	clientID    string
	mount       *kernel.MachineID
	envPolicy   string
	lockEnv     *bool
	agent, mode string
	model       string
	imageModel  string
	imageParams *agentdomain.ImageParams
	// thinking is the requested level word, nil when none is chosen.
	thinking     *kernel.ThinkingLevel
	systemPrompt string
	config       *agentConfig
}

// agentConfig is the old forwardedProps.agent_config, a whole agent
// configuration for this run (old application.RuntimeAgentConfig).
type agentConfig struct {
	SystemPrompt string   `json:"system_prompt"`
	Tools        []string `json:"tools"`
	Skills       []string `json:"skills"`
}

// parseRequest decodes body as owner's chat request.
func parseRequest(body []byte, owner kernel.OwnerID) (request, error) {
	var in runAgentInput
	if err := json.Unmarshal(body, &in); err != nil {
		return request{}, kit.BadInput(kit.CodeInvalidBody, "invalid request body: %v", err)
	}
	if strings.TrimSpace(in.Channel) != "" && !in.SwitchChannel {
		return request{}, kit.BadInput("", "channel requires switchChannel")
	}
	rq := request{thread: strings.TrimSpace(in.ThreadID), session: strings.TrimSpace(in.SessionID), cont: in.Continue,
		switchChannel: in.SwitchChannel, channel: strings.TrimSpace(in.Channel), mount: trimmedMachine(in.MachineID),
		envPolicy: strings.TrimSpace(in.EnvPolicy), lockEnv: in.LockEnv, regenerate: in.Regenerate, parent: in.BranchParentMessageID, fromRoot: in.BranchFromRoot}
	switch {
	case in.Continue && (in.Regenerate || in.BranchFromRoot || in.BranchParentMessageID != nil):
		return request{}, kit.BadInput("", "continue cannot be combined with regenerate or branching")
	case in.Continue && rq.session == "" && rq.thread == "":
		return request{}, kit.BadInput("", "continue requires sessionId or threadId")
	case !in.Continue && in.SwitchChannel:
		return request{}, kit.BadInput("", "switchChannel requires continue")
	case !in.Continue && len(in.Messages) == 0:
		return request{}, kit.BadInput("", "messages is required")
	}
	if !in.Continue {
		last := in.Messages[len(in.Messages)-1]
		c, err := kit.ParseMessage(last, owner)
		if err != nil {
			return request{}, err
		}
		rq.clientID = last.ID
		if c.Role == "user" && (c.HasImage() || c.HasFile()) {
			rq.images = c
		} else {
			rq.message = &msg.Message{Role: c.Role, Content: c.Text}
		}
	}
	if err := rq.props(in.ForwardedProps); err != nil {
		return request{}, err
	}
	rq.runID = strings.TrimSpace(in.RunID)
	if rq.runID == "" {
		rq.runID = newRunID()
	}
	key, err := kit.AdmitKey(rq.runID)
	if err != nil {
		return request{}, err
	}
	rq.key = key
	return rq, nil
}

// props reads forwardedProps: agent (a preset id), mode, model, image_model,
// image_params, thinking, system_prompt and agent_config.
func (rq *request) props(p map[string]any) error {
	rq.agent, _ = p["agent"].(string)
	rq.model, _ = p["model"].(string)
	if raw, ok := p["image_model"]; ok && raw != nil {
		s, isStr := raw.(string)
		if !isStr {
			return kit.BadInput("", "image_model must be a string")
		}
		rq.imageModel = s
	}
	rq.systemPrompt, _ = p["system_prompt"].(string)
	if rq.envPolicy == "" {
		if ep, ok := p["env_policy"].(string); ok {
			rq.envPolicy = strings.TrimSpace(ep)
		}
	}
	cfg, err := parseAgentConfig(p)
	if err != nil {
		return err
	}
	rq.config = cfg
	ip, err := parseImageParams(p)
	if err != nil {
		return err
	}
	rq.imageParams = ip
	if raw, ok := p["mode"]; ok {
		m, isStr := raw.(string)
		if !isStr || (m != string(agentdomain.ModeAgent) && m != string(agentdomain.ModeChat)) {
			return kit.BadInput("", "mode must be agent or chat")
		}
		rq.mode = m
	}
	t, err := kit.ThinkingOf(p["thinking"])
	if err != nil {
		return kit.BadInput("", "%s", err)
	}
	if t != "" {
		rq.thinking = &t
	}
	return nil
}

// parseImageParams decodes top-level forwardedProps.image_params strictly.
// image_params lives beside agent_config (never inside strict agent_config).
func parseImageParams(p map[string]any) (*agentdomain.ImageParams, error) {
	raw, ok := p["image_params"]
	if !ok || raw == nil {
		return nil, nil
	}
	if _, isObj := raw.(map[string]any); !isObj {
		return nil, kit.BadInput("invalid_image_params", "image_params must be an object")
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil, kit.BadInput("invalid_image_params", "invalid image_params: %v", err)
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	var ip agentdomain.ImageParams
	if err := dec.Decode(&ip); err != nil {
		return nil, kit.BadInput("invalid_image_params", "invalid image_params: %v", err)
	}
	if ip.IsZero() {
		return nil, nil
	}
	return &ip, nil
}

// parseAgentConfig decodes agent_config strictly, as old
// internal/api/chat.go parseRuntimeAgent: it must be an object of known
// fields with string lists; an explicit empty list stays empty. No key is
// no config.
func parseAgentConfig(p map[string]any) (*agentConfig, error) {
	raw, ok := p["agent_config"]
	if !ok {
		return nil, nil
	}
	if raw == nil {
		return nil, kit.BadInput("", "agent_config must be an object")
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil, kit.BadInput("", "invalid agent_config: %v", err)
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	var c agentConfig
	if err := dec.Decode(&c); err != nil {
		return nil, kit.BadInput("", "invalid agent_config: %v", err)
	}
	return &c, nil
}

func newRunID() string {
	return kernel.NewID[string]("run_")
}

// trimmedMachine is the request's machineId, trimmed; nil when omitted.
func trimmedMachine(s *string) *kernel.MachineID {
	if s == nil {
		return nil
	}
	m := kernel.MachineID(strings.TrimSpace(*s))
	return &m
}
