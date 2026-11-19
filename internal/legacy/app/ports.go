// Package app imports the old system's database into the new contexts:
// accounts, conversations, model configuration, agents, preferences,
// usage and memory, each through the owning context's own use cases.
package app

import (
	"context"
	"encoding/json"
	"time"
)

// V0 reads the old database, every shape its backfills handled: a column
// added later reads as the default it was added with. User ids are as
// stored, except a tree's legacy "anonymous", which reads as "".
type V0 interface {
	// Users are the distinct user ids any imported table names.
	Users(ctx context.Context) ([]string, error)
	// MaxMessageID is the largest message id, 0 without messages.
	MaxMessageID(ctx context.Context) (int64, error)
	// Trees are user's live trees with their sessions, oldest first.
	Trees(ctx context.Context, user string) ([]Tree, error)
	// Messages are the tree's messages by id.
	Messages(ctx context.Context, tree string) ([]Message, error)
	// Compaction is the session's latest compaction, nil without one.
	Compaction(ctx context.Context, session string) (*Compaction, error)
	// Runs are the tree's runs oldest first, and the sessions the user
	// marked unread.
	Runs(ctx context.Context, user, tree string) ([]Run, []string, error)
	Agents(ctx context.Context, user string) ([]Agent, error)
	Channels(ctx context.Context, user string) (Channels, error)
	Preferences(ctx context.Context, user string) (json.RawMessage, error)
	Usage(ctx context.Context, user string) ([]UsageEvent, error)
	Credits(ctx context.Context, user string) ([]Credit, error)
	Memory(ctx context.Context, user string) (MemoryRows, error)
	Receipts(ctx context.Context, user string) ([]Receipt, error)
}

// V0Blobs reads the old blob store: object keys as the old messages and
// memory name them. A missing object is fs.ErrNotExist.
type V0Blobs interface {
	Get(ctx context.Context, key string) ([]byte, error)
	// List is every key under prefix.
	List(ctx context.Context, prefix string) ([]string, error)
}

// Tree is a session_trees row with its sessions. Pinned is the tree's pin
// of the shape before branches had one (SessionPins false).
type Tree struct {
	ID          string
	Title       string
	Pinned      bool
	SessionPins bool
	CreatedAt   time.Time
	Sessions    []Session
}

// Session is a sessions row.
type Session struct {
	ID              string
	ParentMessageID *int64
	Pinned          bool
	CreatedAt       time.Time
	// The memory columns; HasMemory is false before they existed.
	HasMemory     bool
	MemorySource  string
	MemoryMode    string
	MemoryContext *json.RawMessage
	// Origin is "agent" for a sub-agent's branch, with where it came from.
	Origin                                          string
	ParentTree, ParentSession, RootTree             string
	SpawnDepth                                      int
	SpawnToolCall, SpawnAgent, SpawnAgentName, Task string
}

// Message is a messages row; Mode and AgentID are "" for NULL. AgentName
// is the name of the agents row AgentID names, whoever made it, as the
// old history joined it; "" without one.
type Message struct {
	ID        int64
	Session   string
	ParentID  *int64
	Role      string
	Model     string
	Mode      string
	AgentID   string
	AgentName string
	Data      json.RawMessage
	CreatedAt time.Time
}

// Run is a conversation_runs row; Read tells whether the user acked it.
type Run struct {
	ID, Session, Status string
	Final               int64
	Stop                *json.RawMessage
	StartedAt           time.Time
	Read                bool
}

// Compaction is a session's latest context manifest and the summaries it
// names by artifact id.
type Compaction struct {
	Segments  json.RawMessage
	HighWater int64
	Artifacts map[int64]json.RawMessage
}

// Agent is an agents row; Thinking is the column as text, nil for NULL.
type Agent struct {
	ID, Name, Description, SystemPrompt, Model string
	Thinking                                   *string
	Tools, Skills                              []string
	Position                                   int64
}

// Channels are the user's providers, keys, bindings, catalog and the
// places of the deployment's channels. Catalog is nil without a row.
type Channels struct {
	Providers []Provider
	Bindings  []Binding
	Catalog   json.RawMessage
	Positions []Position
}

// Provider is a providers row with its sealed key, nil without one.
type Provider struct {
	ID, Name, ExecutionMode, MachineID, BaseURL string
	Enabled, InlineImages                       bool
	Formats                                     []string
	Endpoints                                   json.RawMessage
	Position                                    int64
	SealedKey                                   []byte
}

type Binding struct {
	Provider, Model, Override string
	Formats                   []string
}

type Position struct {
	Provider string
	Position int64
}

// UsageEvent is a usage_events row.
type UsageEvent struct {
	ID                                     int64
	UserName, Model, Source, Provider      string
	Prompt, Completion, Cached, CacheWrite int64
	Total                                  int64
	Success                                bool
	Agent                                  string
	CreatedAt                              time.Time
}

// Credit is a channel_credits row.
type Credit struct {
	Provider string
	Balance  int64
}

// MemoryRows are the user's memory pipeline rows.
type MemoryRows struct {
	Outputs        []Stage1Output
	Watermarks     map[string]int64
	MaxThreadCount int64
	NotBefore      int64
}

// Stage1Output is a memory_stage1_outputs row.
type Stage1Output struct {
	ThreadID                string
	SourceUpdatedAt         int64
	RawMemory, Summary      string
	Slug                    *string
	GeneratedAt             int64
	UsageCount, LastUsage   *int64
	Selected                int64
	SelectedSourceUpdatedAt *int64
}

// Receipt is a conversation_import_receipts row.
type Receipt struct {
	Source, Key, Hash, Tree, Session string
	MessageIDs                       []int64
}
