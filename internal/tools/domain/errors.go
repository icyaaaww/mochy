// Package domain holds the tools context's rules: the tool registry, tool
// set assembly and admission, result shaping, background handles, the todo
// list projection and the edit rule. It imports no eino type: the registry
// keeps each tool's model-facing Info as an opaque value.
package domain

import "errors"

// Assembly errors fail startup.
var (
	ErrDuplicateTool    = errors.New("tools: duplicate tool name")
	ErrRegistryFrozen   = errors.New("tools: registry is frozen")
	ErrInvalidToolName  = errors.New("tools: invalid tool name")
	ErrTraitsUndeclared = errors.New("tools: traits not declared")
	ErrToolShape        = errors.New("tools: tool shape does not match its traits")
)

// ErrUnknownToolGroup rejects a selection naming a group no tool has.
var ErrUnknownToolGroup = errors.New("tools: unknown tool group")

// Call errors become error results for the model.
var (
	ErrToolNotInSet = errors.New("tools: tool is not available in this round")
	ErrInvalidArgs  = errors.New("tools: arguments must be a JSON object")
)

// Environment errors. ErrWorldOffline is retryable; the rest are final.
var (
	ErrNeedsWorld     = errors.New("tools: this tool needs an environment and the conversation has none")
	ErrWorldOffline   = errors.New("tools: the environment is temporarily unreachable")
	ErrWorldGone      = errors.New("tools: the environment no longer exists")
	ErrBadHandle      = errors.New("tools: background handle cannot be decoded")
	ErrWebUnavailable = errors.New("tools: no web search backend is configured")
)

// Rule errors become error results for the model.
var (
	ErrEditNoMatch   = errors.New("tools: old text not found in file")
	ErrEditAmbiguous = errors.New("tools: old text occurs more than once; add context or set replace_all")
	//lint:ignore ST1005 model-facing guidance text, worded as the model reads it
	ErrEditNoop    = errors.New("No changes to make: old_string and new_string are exactly the same.")
	ErrTodoInvalid = errors.New("tools: invalid todo item")
)
