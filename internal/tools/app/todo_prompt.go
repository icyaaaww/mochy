package app

// todoPrompt is update_plan's model-facing description.
const todoPrompt = `Keep the task list the app shows to structure your work and track progress. Every request that edits files or runs more than one command gets one (implement-and-test, investigate-then-fix, anything the user listed); only a single-command answer or pure conversation does not.

Never spend a message on this tool alone while work remains: send it in the same message as another tool call (in parallel), so it costs no extra round trip.

- First call: pass {"todos": [...]} in the same message as the very first tool call of the turn. Keep 1–12 short steps (at most ~7 words each, no leading numbering), with step 1 "in_progress" and the rest "pending". Start with a look-around step 1 if needed, then refine once you know the codebase.
- Next step: pass {"advance": true} alongside the tool call that starts the next step. This marks the current "in_progress" step "completed" and starts the next "pending" step.
- Out of order: pass {"done": [2], "start": 4} (1-based step numbers) to mark specific steps completed and/or switch the active step.
- Plan changed: if the scope changes or the user interrupts with new instructions mid-task, resend the full updated list via {"todos": [...]} (or {"todos": []} to clear).
- Closing: once the final step is verified done and before writing your closing answer, call {"advance": true} to check off the last step, then write your answer. If stopped on an error, blocker, or question for the user, leave the unfinished step "in_progress".

Rules:
- Keep at most one step "in_progress" while working, and none when done.
- Only mark a step "completed" when it is fully accomplished (implementation complete, tests passing, no unresolved errors).
- Do not restate the plan as a numbered list in your message text.
`
