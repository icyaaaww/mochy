package scenario

import "time"

// Step is one scripted action. Strings in Path, Body, SQL and the Field and
// Save paths may use {{name}} for a value a Save captured, plus the
// built-ins {{machine}} (the paired computer's id), {{workdir}} (the
// computer's working directory) and {{upstream}} (the fake upstream's base
// URL).
type Step interface{ step() }

// StartServer starts server process Proc on its own port (a second one
// shares the scenario's database) and waits until it is ready.
type StartServer struct {
	Proc           string
	ShutdownBudget time.Duration // 0: the system default
	AskTimeout     time.Duration // 0: the system default
	Machines       bool          // computers may connect
	// Blob marks a scenario that stores files; every server of both
	// systems has a file blob store shared by the scenario's processes.
	Blob bool
	// Web configures the firecrawl web backend at the fake upstream's
	// address, so the web group is registered and nothing leaves the host.
	Web bool
	// Skills are written as the server's global skill directory.
	Skills []Skill
}

// Skill is one global skill: <Name>/SKILL.md with this frontmatter and body.
type Skill struct {
	Name        string
	Description string
	Body        string
}

// Signal sends SIGTERM (Kill false) or SIGKILL to Proc without waiting.
type Signal struct {
	Proc string
	Kill bool
}

// WaitExit waits for Proc to exit and records whether it exited on its own.
type WaitExit struct {
	Proc    string
	Timeout time.Duration
}

// StartComputer pairs a computer with server Proc and runs its client
// behind the harness proxy, then waits until the server lists it online.
type StartComputer struct{ Proc string }

// ComputerOffline cuts every connection of the computer and refuses new
// ones until ComputerOnline.
type ComputerOffline struct{}

// ComputerOnline lets the computer connect again.
type ComputerOnline struct{}

// HTTP sends a JSON request to Proc's /api and records status and body,
// or a multipart form with one file when Multipart is set. Save maps a
// variable to a dotted path in the response body.
type HTTP struct {
	Name      string
	Proc      string
	Method    string
	Path      string
	Body      any
	Multipart *Multipart
	Save      map[string]string
}

// JSON in a Body is the variable it names, sent as raw JSON: a message id
// the old API takes as an integer, or a list a Save captured.
type JSON string

// Multipart is one file of a multipart/form-data body.
type Multipart struct {
	Field       string
	Filename    string
	ContentType string
	Bytes       []byte
}

// OpenSSE starts a stream (POST with Body, or GET when Body is nil) and
// records every frame under Stream until the stream ends.
type OpenSSE struct {
	Stream string
	Proc   string
	Path   string
	Body   any
}

// WaitFor waits until Stream has its Nth event of Type (N 0 means the
// first), and of that name when Name is set (a CUSTOM event's name); Save
// maps variables to paths in that event. SaveOffset names a variable that
// gets the last SSE id seen up to and including that event.
type WaitFor struct {
	Stream     string
	Type       string
	Name       string
	N          int
	Timeout    time.Duration
	Save       map[string]string
	SaveOffset string
}

// WaitStreamEnd waits until Stream closed and records how it ended.
type WaitStreamEnd struct {
	Stream  string
	Timeout time.Duration
}

// CloseStream closes Stream from the client side. The record keeps the
// frames up to and including the first event of type Through (all frames
// when empty), so a frame racing the close is never recorded.
type CloseStream struct {
	Stream  string
	Through string
}

// WaitGate waits until a reply is held at the upstream gate.
type WaitGate struct {
	Gate    string
	Timeout time.Duration
}

// ReleaseGate lets the held reply continue.
type ReleaseGate struct{ Gate string }

// Sleep pauses, for timing scenarios.
type Sleep struct{ For time.Duration }

// Poll repeats a GET until the value at Field in its body equals Want (or,
// with Absent, until Field is not there), then records the last response.
// It records a timeout instead of failing.
//
// Feeds are devices opened by Follow, and Path must be the activity list:
// the poll is also done only once every named device shows the list the GET
// returned. A device behind it is waited for on its own next frame; one that
// stays behind makes the poll record matched false and name the device.
type Poll struct {
	Name    string
	Proc    string
	Path    string
	Field   string
	Want    any
	Absent  bool
	Timeout time.Duration
	Save    map[string]string
	Feeds   []string
}

// Follow opens the activity feed as one more device of the account and
// waits for its first frame, the snapshot a joining device gets. The frames
// are folded the way a client folds them and never recorded: how a burst
// coalesces into frames is no behaviour, what the device shows once it has
// caught up is (Poll.Feeds).
type Follow struct {
	Feed    string
	Proc    string
	Timeout time.Duration
}

// Check waits until a computer fact (CheckAlive, CheckSpools or CheckLog)
// equals Want, or the timeout passes, and records the value it saw.
// Timeout 0 reads once.
type Check struct {
	Name    string
	What    string
	Arg     string
	Want    any
	Timeout time.Duration
}

// Computer facts a Check reads.
const (
	CheckAlive  = "alive"  // Arg: a pid file in the work dir; bool
	CheckSpools = "spools" // the client's spooled outputs; int
	CheckLog    = "log"    // Arg: text the client log must contain; bool
)

// WaitUpstream waits until Lane got N requests and records whether it did.
type WaitUpstream struct {
	Lane    string
	N       int
	Timeout time.Duration
}

// Probe is an old-only read-only SQL query; its rows go to the record and
// are never compared.
type Probe struct {
	Name string
	SQL  string
}

func (StartServer) step()     {}
func (Signal) step()          {}
func (WaitExit) step()        {}
func (StartComputer) step()   {}
func (ComputerOffline) step() {}
func (ComputerOnline) step()  {}
func (HTTP) step()            {}
func (OpenSSE) step()         {}
func (WaitFor) step()         {}
func (WaitStreamEnd) step()   {}
func (CloseStream) step()     {}
func (WaitGate) step()        {}
func (ReleaseGate) step()     {}
func (Sleep) step()           {}
func (Poll) step()            {}
func (Follow) step()          {}
func (Check) step()           {}
func (WaitUpstream) step()    {}
func (Probe) step()           {}
