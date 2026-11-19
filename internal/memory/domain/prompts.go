package domain

import (
	"embed"
	"fmt"
	"path"
	"strings"
	"unicode/utf8"
)

//go:embed templates/*.md
var templates embed.FS

// Template returns an unmodified template of the pinned upstream revision.
func Template(name string) (string, error) {
	b, err := templates.ReadFile("templates/" + name + ".md")
	return string(b), err
}

// template is a template the package embeds; a missing one is a build
// error, never a runtime state.
func template(name string) string {
	t, err := Template(name)
	if err != nil {
		panic(err)
	}
	return t
}

func floorBoundary(s string, n int) int {
	n = min(n, len(s))
	for n > 0 && n < len(s) && !utf8.RuneStart(s[n]) {
		n--
	}
	return n
}

func ceilBoundary(s string, n int) int {
	for n < len(s) && !utf8.RuneStart(s[n]) {
		n++
	}
	return n
}

// TruncateTokens matches codex-utils-string: four bytes count as one
// approximate token; the kept head and tail end on rune boundaries and the
// marker is outside the kept budget.
func TruncateTokens(s string, tokens int) string {
	budget := max(tokens, 0) * 4
	if len(s) <= budget {
		return s
	}
	return s[:floorBoundary(s, budget/2)] + fmt.Sprintf("…%d tokens truncated…", (len(s)-budget+3)/4) + s[ceilBoundary(s, len(s)-(budget-budget/2)):]
}

// TruncateBytes keeps budget bytes, half from each end, on rune boundaries.
func TruncateBytes(s string, budget int) string {
	if len(s) <= budget {
		return s
	}
	left, right := floorBoundary(s, budget/2), ceilBoundary(s, len(s)-(budget-budget/2))
	return s[:left] + fmt.Sprintf("…%d chars truncated…", utf8.RuneCountInString(s[left:right])) + s[right:]
}

// ReadContext renders the read template over summary and splits it into
// fragments of at most 8,900 UTF-8 bytes. An empty or invalid summary
// contributes nothing.
func ReadContext(summary, basePath string) []string {
	summary = strings.TrimSpace(summary)
	if summary == "" || !utf8.ValidString(summary) {
		return nil
	}
	text := strings.NewReplacer("{{ base_path }}", basePath, "{{ memory_summary }}", TruncateTokens(summary, 2500)).Replace(template("read_path_v2"))
	return splitPolicy(text)
}

// ConsolidationPrompt renders the consolidation template for root, with
// the extension blocks only when extensionsExist, as upstream renders them
// only for a memory root whose extensions directory exists.
func ConsolidationPrompt(root string, extensionsExist bool) string {
	folder, inputs := "", ""
	if extensionsExist {
		extensions := path.Join(root, "extensions")
		folder = strings.ReplaceAll(template("extensions_folder_structure"), "{{ memory_extensions_root }}", extensions)
		inputs = strings.ReplaceAll(template("extensions_primary_inputs"), "{{ memory_extensions_root }}", extensions)
	}
	return strings.NewReplacer("{{ memory_root }}", root, "{{ memory_extensions_folder_structure }}", folder,
		"{{ memory_extensions_primary_inputs }}", inputs, "{{ phase2_workspace_diff_file }}", DiffFile).Replace(template("consolidation_v2"))
}

// ValidSummary is the summary format: v1 on the first line, the four fixed
// sections, under 10,000 UTF-8 bytes.
func ValidSummary(summary string) bool {
	first, _, _ := strings.Cut(summary, "\n")
	if strings.TrimSuffix(first, "\r") != "v1" || len(summary) >= 10000 || !utf8.ValidString(summary) {
		return false
	}
	headings := map[string]bool{"## User Profile": false, "## User preferences": false, "## General Tips": false, "## What's in Memory": false}
	for line := range strings.SplitSeq(summary, "\n") {
		if _, ok := headings[strings.TrimSpace(line)]; ok {
			headings[strings.TrimSpace(line)] = true
		}
	}
	for _, found := range headings {
		if !found {
			return false
		}
	}
	return true
}

// StageOneInput renders the stage-1 input of source over contents, split
// as the read path is.
func StageOneInput(source SourceMetadata, contents string) []string {
	branch := source.GitBranch
	if branch == "" {
		branch = "unknown"
	}
	text := strings.NewReplacer("{{ rollout_path }}", source.RolloutPath, "{{ rollout_cwd }}", source.CWD,
		"{{ rollout_git_branch }}", branch, "{{ rollout_contents }}", contents).Replace(template("stage_one_input_v2"))
	return splitPolicy(text)
}

// StageOneInstruction is the stage-1 system prompt.
func StageOneInstruction() string { return template("stage_one_system_v2") }

// AdHocInstructions is the seeded extensions/ad_hoc/instructions.md.
func AdHocInstructions() string { return template("ad_hoc_instructions") }

func splitPolicy(text string) []string {
	var out []string
	for len(text) > 0 {
		n := floorBoundary(text, 8900)
		out = append(out, text[:n])
		text = text[n:]
	}
	return out
}
