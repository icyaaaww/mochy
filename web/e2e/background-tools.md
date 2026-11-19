# Background tool E2E

These tests use the normal chat page, a real backend, Docker Bash and the configured
chat model. Start Chrome with remote debugging enabled and run the script from a
shell; it talks directly to CDP and creates its own disposable browser context.
The backend must be an isolated test instance with authentication disabled.

```sh
CDP_URL=http://localhost:9222 \
E2E_UI_URL=http://127.0.0.1:5402 \
E2E_API_URL=http://127.0.0.1:52538 \
bun run e2e:background success
```

Run each scenario separately: `success`, `cancel`, `failed`, `timeout`, `automatic`,
`sendnow`, `stoprun`, `restart`. For `restart`, wait for the script to print `restart-ready`,
then restart only the isolated test backend; the script checks interrupted status
and recovery after reload. Use `E2E_MOBILE=1` for a 390 × 844 viewport. `automatic` uses a real
130-second command and verifies that background registration does not happen before
120 seconds. Do not shorten the production timer for this test.

`success` covers initial receipt, reload while running, switching conversations,
network loss and recovery, completion, continuation and terminal-state hydration.
`cancel` blocks the first cancellation request, verifies the retry UI, retries,
checks idempotent cancellation and verifies the final state after a reload.
`stoprun` stops the current reply while a separate task runs in the background,
then verifies that completion is delivered and the assistant resumes automatically
without sending another user message.
`sendnow` queues a second message through the composer and clicks its immediate
delivery control while Bash is running.

Every scenario asserts one task, its final backend status and visible UI status,
absence of the stop button after completion, no JavaScript exceptions and no failed
conversation run. JSON evidence and a screenshot are saved under
`test-results/background-tools` (override with `E2E_OUTPUT_DIR`). Test conversations
remain in the isolated backend for diagnosis; never aim these mutation tests at a
shared production account.

Run backend PostgreSQL, Docker and model protocol E2E as documented in
`devops-backend/docs/async-tools.md`. Frontend unit tests separately cover stale
responses, conversation switches, activity refreshes and component error states.
