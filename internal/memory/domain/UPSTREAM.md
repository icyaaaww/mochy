# OpenAI Codex memory derivations

Source: `github.com/openai/codex` at commit `6ae8b8aa7c608730d4315d59c5c081897ae02780`,
under its Apache-2.0 license (`LICENSE.codex` here).

Mochy replaced the original two-stage Codex memory pipeline and prompt templates
with its own topic-card and section-summary engine, retaining the following
derived pieces:

- `internal/memory/domain/config.go`, `files.go` and `state.go`: `.agents/memories`
  root layout constants and legacy stage-1 migration record, workspace path
  scoping (`ScopedPath`, ported from `memories/write/src/workspace.rs`) and
  middle-truncation (`TruncateBytes`, ported from `utils/string/src/truncate.rs`).
- `internal/memory/data/migrations/{pg,sqlite}/0002_memory_pipeline.sql`,
  `internal/memory/data/state.go` and `internal/memory/data/restore.go`: legacy
  pipeline tables (`memory_stage1_outputs`, `memory_stage1_progress`,
  `memory_consolidation_progress`) translated from upstream
  `state/memory_migrations` (0001 and 0002) per owner, kept for one-shot card
  migration and rollback compatibility.
- `internal/msg/redact/redact.go`: initial secret-redaction patterns and
  `[REDACTED_SECRET]` marker ported from `codex-secrets`, extended with
  additional token and preview-tail patterns.
