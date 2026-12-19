package domain

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/mochyai/mochy/internal/tool"
)

// ToolUpdatePlan is the tool whose results the todo state folds.
const ToolUpdatePlan = "update_plan"

// LegacyPlanTool is read only from existing conversations, never registered for new calls.
const LegacyPlanTool = "TodoWrite"

func isPlanCall(name string) bool {
	return name == ToolUpdatePlan || name == LegacyPlanTool
}

// TodoDisplayKey is the display metadata key under which update_plan persists
// its resolved TodoDisplay snapshot.
const TodoDisplayKey = "todo"

// TodoStatus is where a todo item stands.
type TodoStatus = tool.TodoStatus

const (
	TodoPending    = tool.TodoPending
	TodoInProgress = tool.TodoInProgress
	TodoCompleted  = tool.TodoCompleted
)

// TodoItem is one entry of a todo list.
type TodoItem = tool.TodoItem

// TodoArgs are the arguments of update_plan: either a full replacement list
// (todos) or an incremental update (advance, or 1-based done/start).
type TodoArgs struct {
	Todos   []TodoItem `json:"todos"`
	Advance bool       `json:"advance"`
	Done    []int      `json:"done"`
	Start   *int       `json:"start"`
}

// TodoAction classifies the transition an update_plan call performed.
type TodoAction string

const (
	TodoActionInit     TodoAction = "init"
	TodoActionReplace  TodoAction = "replace"
	TodoActionAdvance  TodoAction = "advance"
	TodoActionUpdate   TodoAction = "update"
	TodoActionComplete TodoAction = "complete"
	TodoActionClear    TodoAction = "clear"
)

// TodoDisplayStep identifies one 1-based step for UI display metadata.
type TodoDisplayStep struct {
	Step    int    `json:"step"`
	Content string `json:"content"`
}

// TodoDisplay is the UI-only display snapshot persisted on a successful
// update_plan tool result under TodoDisplayKey. Active is the current in_progress
// step (if any); Started is set only when Active changed from the prior active
// step.
type TodoDisplay struct {
	Action    TodoAction        `json:"action"`
	Todos     []TodoItem        `json:"todos"`
	Active    *TodoDisplayStep  `json:"active,omitempty"`
	Started   *TodoDisplayStep  `json:"started,omitempty"`
	Completed []TodoDisplayStep `json:"completed,omitempty"`
}

// TodoTransition is the resolved outcome of applying an update_plan call to the
// prior open todo list. Items holds the resolved list before normalize clears
// an all-completed list; Open holds normalize(Items).
type TodoTransition struct {
	Action    TodoAction
	Items     []TodoItem
	Open      []TodoItem
	Active    *TodoDisplayStep
	Started   *TodoDisplayStep
	Completed []TodoDisplayStep
}

// Display returns the JSON-serializable display snapshot for tr.
func (tr TodoTransition) Display() TodoDisplay {
	todos := make([]TodoItem, len(tr.Items))
	copy(todos, tr.Items)
	var active *TodoDisplayStep
	if tr.Active != nil {
		cp := *tr.Active
		active = &cp
	}
	var started *TodoDisplayStep
	if tr.Started != nil {
		cp := *tr.Started
		started = &cp
	}
	var completed []TodoDisplayStep
	if len(tr.Completed) > 0 {
		completed = make([]TodoDisplayStep, len(tr.Completed))
		copy(completed, tr.Completed)
	}
	return TodoDisplay{
		Action:    tr.Action,
		Todos:     todos,
		Active:    active,
		Started:   started,
		Completed: completed,
	}
}

// ValidateTodos checks every item and enforces the single in_progress step
// invariant; the error wraps ErrTodoInvalid.
func ValidateTodos(items []TodoItem) error {
	inProg := 0
	for i, it := range items {
		switch {
		case strings.TrimSpace(it.Content) == "":
			return todoError(fmt.Sprintf("todo[%d]: content cannot be empty", i))
		case !it.Status.Valid():
			return todoError(fmt.Sprintf("todo[%d]: invalid status %q, must be one of: pending, in_progress, completed",
				i, it.Status))
		}
		if it.Status == TodoInProgress {
			inProg++
		}
	}
	if inProg > 1 {
		return todoError(fmt.Sprintf("at most one step may be in_progress at a time (got %d)", inProg))
	}
	return nil
}

// ApplyTodoJSON parses rawArgs and applies them to prev.
func ApplyTodoJSON(prev []TodoItem, rawArgs string) (TodoTransition, error) {
	var a TodoArgs
	if err := json.Unmarshal([]byte(rawArgs), &a); err != nil {
		return TodoTransition{}, todoError(fmt.Sprintf("invalid arguments: %v", err))
	}
	return ApplyTodo(prev, a)
}

// ApplyTodo validates and applies a to prev, returning the transition or an
// error wrapping ErrTodoInvalid.
func ApplyTodo(prev []TodoItem, a TodoArgs) (TodoTransition, error) {
	hasInc := a.Advance || len(a.Done) > 0 || a.Start != nil
	if a.Todos != nil {
		if hasInc {
			return TodoTransition{}, todoErrorWithPlan("cannot combine todos with advance, done, or start; pass either todos or an incremental update", prev)
		}
		return applyTodoFull(prev, a.Todos)
	}
	if a.Advance && (len(a.Done) > 0 || a.Start != nil) {
		return TodoTransition{}, todoErrorWithPlan("cannot combine advance with done or start", prev)
	}
	if !hasInc {
		return TodoTransition{}, todoErrorWithPlan("provide todos to set the plan, advance: true to move to the next step, or done/start to update steps by number", prev)
	}
	if a.Advance {
		return applyTodoAdvance(prev)
	}
	return applyTodoUpdate(prev, a.Done, a.Start)
}

func applyTodoFull(prev, items []TodoItem) (TodoTransition, error) {
	if err := ValidateTodos(items); err != nil {
		return TodoTransition{}, err
	}
	next := make([]TodoItem, len(items))
	copy(next, items)
	var action TodoAction
	switch {
	case len(next) == 0:
		action = TodoActionClear
	case AllTodosCompleted(next):
		action = TodoActionComplete
	case len(prev) == 0:
		action = TodoActionInit
	default:
		action = TodoActionReplace
	}
	var completed []TodoDisplayStep
	for i, it := range next {
		if it.Status == TodoCompleted && (i >= len(prev) || prev[i].Status != TodoCompleted || prev[i].Content != it.Content) {
			completed = append(completed, TodoDisplayStep{Step: i + 1, Content: it.Content})
		}
	}
	active := activeTodoStep(next)
	return TodoTransition{
		Action:    action,
		Items:     next,
		Open:      normalize(next),
		Active:    active,
		Started:   startedTodoStep(prev, active),
		Completed: completed,
	}, nil
}

func applyTodoAdvance(prev []TodoItem) (TodoTransition, error) {
	if len(prev) == 0 {
		return TodoTransition{}, todoError("no active plan to advance; pass todos with the full plan first")
	}
	next := make([]TodoItem, len(prev))
	copy(next, prev)
	activeIdx := -1
	for i, it := range next {
		if it.Status == TodoInProgress {
			activeIdx = i
			break
		}
	}
	var completed []TodoDisplayStep
	if activeIdx >= 0 {
		next[activeIdx].Status = TodoCompleted
		completed = append(completed, TodoDisplayStep{Step: activeIdx + 1, Content: next[activeIdx].Content})
		started := false
		for i := activeIdx + 1; i < len(next); i++ {
			if next[i].Status == TodoPending {
				next[i].Status = TodoInProgress
				started = true
				break
			}
		}
		if !started {
			for i := 0; i < activeIdx; i++ {
				if next[i].Status == TodoPending {
					next[i].Status = TodoInProgress
					break
				}
			}
		}
	} else {
		for i := range next {
			if next[i].Status == TodoPending {
				next[i].Status = TodoInProgress
				break
			}
		}
	}
	action := TodoActionAdvance
	if AllTodosCompleted(next) {
		action = TodoActionComplete
	}
	active := activeTodoStep(next)
	return TodoTransition{
		Action:    action,
		Items:     next,
		Open:      normalize(next),
		Active:    active,
		Started:   startedTodoStep(prev, active),
		Completed: completed,
	}, nil
}

func applyTodoUpdate(prev []TodoItem, done []int, start *int) (TodoTransition, error) {
	if len(prev) == 0 {
		return TodoTransition{}, todoErrorWithPlan("no active plan to update; pass todos with the full plan first", prev)
	}
	for _, d := range done {
		if d < 1 || d > len(prev) {
			return TodoTransition{}, todoErrorWithPlan(fmt.Sprintf("done step %d out of range (1..%d)", d, len(prev)), prev)
		}
	}
	if start != nil {
		s := *start
		if s < 1 || s > len(prev) {
			return TodoTransition{}, todoErrorWithPlan(fmt.Sprintf("start step %d out of range (1..%d)", s, len(prev)), prev)
		}
		if slices.Contains(done, s) {
			return TodoTransition{}, todoErrorWithPlan(fmt.Sprintf("step %d cannot be in both done and start", s), prev)
		}
	}
	next := make([]TodoItem, len(prev))
	copy(next, prev)
	var completed []TodoDisplayStep
	for _, d := range done {
		idx := d - 1
		if next[idx].Status != TodoCompleted {
			next[idx].Status = TodoCompleted
			completed = append(completed, TodoDisplayStep{Step: d, Content: next[idx].Content})
		}
	}
	if start != nil {
		sIdx := *start - 1
		for i := range next {
			if i != sIdx && next[i].Status == TodoInProgress {
				next[i].Status = TodoPending
			}
		}
		next[sIdx].Status = TodoInProgress
	}
	action := TodoActionUpdate
	if AllTodosCompleted(next) {
		action = TodoActionComplete
	}
	active := activeTodoStep(next)
	return TodoTransition{
		Action:    action,
		Items:     next,
		Open:      normalize(next),
		Active:    active,
		Started:   startedTodoStep(prev, active),
		Completed: completed,
	}, nil
}

func activeTodoStep(items []TodoItem) *TodoDisplayStep {
	for i, it := range items {
		if it.Status == TodoInProgress {
			return &TodoDisplayStep{Step: i + 1, Content: it.Content}
		}
	}
	return nil
}

// startedTodoStep returns active only when it was not already the active step
// (same 1-based position and content) in prev.
func startedTodoStep(prev []TodoItem, active *TodoDisplayStep) *TodoDisplayStep {
	if active == nil {
		return nil
	}
	prevActive := activeTodoStep(prev)
	if prevActive != nil && active.Step == prevActive.Step && active.Content == prevActive.Content {
		return nil
	}
	cp := *active
	return &cp
}

func todoErrorWithPlan(msg string, prev []TodoItem) error {
	if len(prev) == 0 {
		return todoError(msg)
	}
	return todoError(msg + "\n" + FormatNumberedTodos(prev))
}

// FormatTodoResult formats the concise model-facing result text for tr.
func FormatTodoResult(tr TodoTransition) string {
	switch tr.Action {
	case TodoActionClear:
		return "Plan cleared."
	case TodoActionComplete:
		if len(tr.Items) == 1 {
			return "Plan completed (1 step). Write your closing response to the user now."
		}
		return fmt.Sprintf("All %d steps completed. Write your closing response to the user now.", len(tr.Items))
	case TodoActionInit, TodoActionReplace:
		if tr.Active != nil {
			return fmt.Sprintf("Plan shown (%d %s; active: #%d %s).", len(tr.Items), todoStepWord(len(tr.Items)), tr.Active.Step, tr.Active.Content)
		}
		return fmt.Sprintf("Plan shown (%d %s).", len(tr.Items), todoStepWord(len(tr.Items)))
	case TodoActionAdvance, TodoActionUpdate:
		if len(tr.Completed) > 0 {
			prefix := formatCompletedPrefix(tr.Completed)
			if tr.Active != nil {
				return fmt.Sprintf("%s; now on #%d: %s.", prefix, tr.Active.Step, tr.Active.Content)
			}
			return fmt.Sprintf("%s (%d pending).", prefix, countPendingTodos(tr.Items))
		}
		if tr.Active != nil {
			return fmt.Sprintf("Now on #%d: %s.", tr.Active.Step, tr.Active.Content)
		}
		return fmt.Sprintf("Plan shown (%d %s).", len(tr.Items), todoStepWord(len(tr.Items)))
	default:
		return fmt.Sprintf("Plan shown (%d %s).", len(tr.Items), todoStepWord(len(tr.Items)))
	}
}

func todoStepWord(n int) string {
	if n == 1 {
		return "step"
	}
	return "steps"
}

func formatCompletedPrefix(steps []TodoDisplayStep) string {
	if len(steps) == 1 {
		return fmt.Sprintf("Step #%d completed", steps[0].Step)
	}
	nums := make([]string, len(steps))
	for i, s := range steps {
		nums[i] = fmt.Sprintf("#%d", s.Step)
	}
	return "Steps " + strings.Join(nums, ", ") + " completed"
}

func countPendingTodos(items []TodoItem) int {
	n := 0
	for _, it := range items {
		if it.Status == TodoPending {
			n++
		}
	}
	return n
}

// todoError is a validation failure worded as the model reads it.
type todoError string

func (e todoError) Error() string { return string(e) }
func (todoError) Unwrap() error   { return ErrTodoInvalid }

// AllTodosCompleted reports whether no item is open; true for an empty list.
func AllTodosCompleted(items []TodoItem) bool {
	for _, it := range items {
		if it.Status != TodoCompleted {
			return false
		}
	}
	return true
}

// normalize is the list a valid write leaves: a list whose items are all
// completed is cleared, so a finished list does not keep coming back.
func normalize(items []TodoItem) []TodoItem {
	if AllTodosCompleted(items) {
		return []TodoItem{}
	}
	return append([]TodoItem{}, items...)
}

// IsToolErrorResult reports whether a tool result's text is an error: a
// JSON object with an "error" field, or text starting with "[error]".
func IsToolErrorResult(text string) bool {
	trimmed := strings.TrimSpace(text)
	var payload map[string]any
	if err := json.Unmarshal([]byte(trimmed), &payload); err == nil {
		_, ok := payload["error"]
		return ok
	}
	return strings.HasPrefix(trimmed, "[error]")
}
