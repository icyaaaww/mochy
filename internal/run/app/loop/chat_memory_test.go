package loop_test

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/inject"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/msg/wire"
	app "github.com/mochyai/mochy/internal/run/app/loop"
	domain "github.com/mochyai/mochy/internal/run/domain/loop"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

const pinnedMemory = "pinned memory fact"

// sectionMemory records what each epoch was opened for and answers with
// one memory fragment; modes records the mode each boundary was asked in.
type sectionMemory struct {
	mu       sync.Mutex
	sections [][]string
	readOnly []bool
	modes    []string
}

func (s *sectionMemory) ContributeEpoch(_ context.Context, r inject.EpochReq) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sections = append(s.sections, slices.Clone(r.MemorySections))
	s.readOnly = append(s.readOnly, r.MemoryReadOnly)
	return []string{pinnedMemory}, nil
}

func (s *sectionMemory) Contribute(_ context.Context, r inject.Req) ([]wire.Node, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.modes = append(s.modes, r.Mode)
	return nil, nil
}

func (s *sectionMemory) epochs() [][]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.sections)
}

// memoryHarness is a harness whose runs load memory sections through mem,
// with the scope re-bake policy wired, every call answered by m. mode and
// sections set each later run's config.
func memoryHarness(t *testing.T, newHarness harnessFactory, mem *sectionMemory, m *windowModel, mode *string, sections *[]string) *harness {
	h := newHarness(t)
	h.system = "SYS"
	h.epochContrib = []inject.EpochContributor{mem}
	h.contrib = []inject.Contributor{mem}
	h.rebake = domain.ScopeRebakePolicy
	var purposes []string
	windowed(h, m, nil, &purposes)
	h.spec = func(s *app.AttemptSpec) {
		s.Config.Mode, s.Config.MemorySections = *mode, *sections
	}
	return h
}

func (s *sectionMemory) readOnlyTiers() []bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.readOnly)
}

func epochCount(h *harness) int {
	n := 0
	for _, e := range h.mem.RawEntries() {
		if _, ok := e.Entry.(wire.ContextEpochEntry); ok {
			n++
		}
	}
	return n
}

func userTurn(h *harness, id, text string) {
	h.mem.Seed(msg.Node{ID: kernel.NodeID(id), Meta: msg.NodeMeta{Kind: wire.RoleUser}, Msg: schema.UserMessage(text)})
}

func lastRequest(t *testing.T, m *windowModel) []*schema.Message {
	t.Helper()
	all := m.requests()
	if len(all) == 0 {
		t.Fatal("no request sent")
	}
	return all[len(all)-1]
}

// An agent run loads its sections' memory; a chat run of the same branch
// sends none and opens no new epoch, nor does the switch back, whose
// request carries the memory again. The epoch's memory stays out of chat
// requests when the deployment no longer contributes memory.
func TestChatRequestsCarryNoMemory(t *testing.T) {
	t.Parallel()
	harnesses(t, func(t *testing.T, newHarness harnessFactory) {
		mem := &sectionMemory{}
		m := &windowModel{window: 1_000_000}
		mode, sections := wire.ModeAgent, []string{"work"}
		h := memoryHarness(t, newHarness, mem, m, &mode, &sections)

		h.mem.AddInput("go", 1)
		if _, err := h.driveRun(t.Context(), "r1", false); err != nil {
			t.Fatal(err)
		}
		if !hasContent(lastRequest(t, m), pinnedMemory) {
			t.Fatalf("agent request without memory: %v", short(lastRequest(t, m)))
		}
		if got := mem.epochs(); len(got) != 1 || !slices.Equal(got[0], []string{"work"}) {
			t.Fatalf("epochs opened for %v, want [[work]]", got)
		}

		mode, sections = wire.ModeChat, nil
		userTurn(h, "u-chat", "as a chat")
		if _, err := h.driveRun(t.Context(), "r2", false); err != nil {
			t.Fatal(err)
		}
		if req := lastRequest(t, m); hasContent(req, pinnedMemory) || !hasContent(req, "as a chat") {
			t.Fatalf("chat request = %v", short(req))
		}

		mode, sections = wire.ModeAgent, []string{"work"}
		userTurn(h, "u-agent", "as the agent")
		if _, err := h.driveRun(t.Context(), "r3", false); err != nil {
			t.Fatal(err)
		}
		if !hasContent(lastRequest(t, m), pinnedMemory) {
			t.Fatalf("memory missing after switching back: %v", short(lastRequest(t, m)))
		}
		if n := epochCount(h); n != 1 || len(mem.epochs()) != 1 {
			t.Fatalf("switching modes opened epochs: %d stored, %d asked", n, len(mem.epochs()))
		}
		if !slices.Equal(mem.modes, []string{wire.ModeAgent, wire.ModeChat, wire.ModeAgent}) {
			t.Fatalf("boundary contributors asked in modes %v", mem.modes)
		}

		h.epochContrib, h.contrib, h.rebake = nil, nil, nil
		mode, sections = wire.ModeChat, nil
		userTurn(h, "u-off", "memory off now")
		if _, err := h.driveRun(t.Context(), "r4", false); err != nil {
			t.Fatal(err)
		}
		if hasContent(lastRequest(t, m), pinnedMemory) {
			t.Fatalf("chat request shows the older epoch's memory: %v", short(lastRequest(t, m)))
		}
	})
}

// An agent without file-writing tools opens its epoch with the read-only
// memory guide; a chat run keeps that epoch; the agent gaining Write opens
// a new epoch with the writable guide.
func TestMemoryGuideFollowsTheAgentsFileTools(t *testing.T) {
	t.Parallel()
	harnesses(t, func(t *testing.T, newHarness harnessFactory) {
		mem := &sectionMemory{}
		m := &windowModel{window: 1_000_000}
		mode, sections := wire.ModeAgent, []string{"work"}
		h := memoryHarness(t, newHarness, mem, m, &mode, &sections)
		h.mem.AddInput("go", 1)
		if _, err := h.driveRun(t.Context(), "r1", false); err != nil {
			t.Fatal(err)
		}
		mode = wire.ModeChat
		userTurn(h, "u-chat", "as a chat")
		if _, err := h.driveRun(t.Context(), "r2", false); err != nil {
			t.Fatal(err)
		}
		mode = wire.ModeAgent
		h.tool(toolsdomain.ToolWrite, idem, reply("written"))
		userTurn(h, "u-write", "with Write")
		if _, err := h.driveRun(t.Context(), "r3", false); err != nil {
			t.Fatal(err)
		}
		if got := mem.readOnlyTiers(); !slices.Equal(got, []bool{true, false}) {
			t.Fatalf("epochs opened read-only %v, want [true false]", got)
		}
	})
}

// The agent's sections changing on the branch opens a new epoch for them;
// the same set in another order does not.
func TestAnotherSectionSetRebakes(t *testing.T) {
	t.Parallel()
	harnesses(t, func(t *testing.T, newHarness harnessFactory) {
		mem := &sectionMemory{}
		m := &windowModel{window: 1_000_000}
		mode, sections := wire.ModeAgent, []string{"work", "home"}
		h := memoryHarness(t, newHarness, mem, m, &mode, &sections)
		h.mem.AddInput("go", 1)
		if _, err := h.driveRun(t.Context(), "r1", false); err != nil {
			t.Fatal(err)
		}
		sections = []string{"home", "work"}
		userTurn(h, "u2", "reordered")
		if _, err := h.driveRun(t.Context(), "r2", false); err != nil {
			t.Fatal(err)
		}
		sections = []string{"home"}
		userTurn(h, "u3", "another agent")
		if _, err := h.driveRun(t.Context(), "r3", false); err != nil {
			t.Fatal(err)
		}
		var reasons []string
		for _, e := range h.mem.RawEntries() {
			if ep, ok := e.Entry.(wire.ContextEpochEntry); ok {
				reasons = append(reasons, ep.Reason)
			}
		}
		if !slices.Equal(reasons, []string{wire.EpochReasonInitial, "memory_scope_changed"}) {
			t.Fatalf("epoch reasons = %v", reasons)
		}
		if got := mem.epochs(); len(got) != 2 || !slices.Equal(got[1], []string{"home"}) {
			t.Fatalf("epochs opened for %v", got)
		}
	})
}

// A chat run's summary requests carry no memory, whether the run compacts
// on its own (proactive) or is a manual compaction under chat settings;
// the epoch the compaction opens keeps the branch's sections.
func TestChatSummaryRequestsCarryNoMemory(t *testing.T) {
	t.Parallel()
	harnesses(t, func(t *testing.T, newHarness harnessFactory) {
		for _, manual := range []bool{false, true} {
			name := "proactive"
			if manual {
				name = "manual"
			}
			t.Run(name, func(t *testing.T) {
				mem := &sectionMemory{}
				m := &windowModel{window: 1_000_000}
				mode, sections := wire.ModeAgent, []string{"work"}
				h := memoryHarness(t, newHarness, mem, m, &mode, &sections)
				h.mem.AddInput("go", 1)
				if _, err := h.driveRun(t.Context(), "r1", false); err != nil {
					t.Fatal(err)
				}
				h.mem.Seed(msg.Node{ID: "a-used", Meta: msg.NodeMeta{Kind: wire.RoleAssistant, Origin: wire.Origin{Run: "r0"},
					Usage: &wire.TokenUsage{Input: 1000, Output: 100}}, Msg: schema.AssistantMessage("earlier answer", nil)})
				userTurn(h, "u2", "turn two "+strings.Repeat("q", 400))
				mode, sections = wire.ModeChat, nil
				h.spec = func(s *app.AttemptSpec) {
					s.Config.Mode, s.Config.MemorySections = mode, sections
					if manual {
						s.Kind, s.CompactOnly = "compact", true
					} else {
						s.Config.CompactionThreshold = 50
					}
				}
				if _, err := h.driveRun(t.Context(), "r2", false); err != nil {
					t.Fatal(err)
				}
				sums := m.summaryRequests()
				if len(sums) == 0 {
					t.Fatal("no summary request sent")
				}
				for _, s := range sums {
					if hasContent(s, pinnedMemory) {
						t.Fatalf("chat summary request carries memory: %v", short(s))
					}
				}
				for _, req := range m.requests()[1:] {
					if hasContent(req, pinnedMemory) {
						t.Fatalf("chat request carries memory: %v", short(req))
					}
				}
				for _, got := range mem.epochs() {
					if !slices.Equal(got, []string{"work"}) {
						t.Fatalf("epochs opened for %v, want the branch's [work]", mem.epochs())
					}
				}
			})
		}
	})
}
