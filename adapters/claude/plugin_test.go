// Package claude_test validates the non-Go Claude Code plugin artifacts
// under this directory: the manifest, the hooks manifest, the agent and
// skill markdown, and their consistency with the internal/guard
// PreToolUse contract and internal/run wire contracts they mirror. These
// are ordinary Go tests so `go test ./...` catches drift without a
// separate host-specific test runner. Cross-host invariants shared with
// the Codex adapter live in internal/adaptertest (PRD §23's shared
// parity layer); this file only holds Claude-specific fixtures and
// checks.
package claude_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/kninetimmy/orch/internal/adaptertest"
	"github.com/kninetimmy/orch/internal/cli"
	"github.com/kninetimmy/orch/internal/config"
	"github.com/kninetimmy/orch/internal/grant"
	"github.com/kninetimmy/orch/internal/guard"
	"github.com/kninetimmy/orch/internal/metrics"
	"github.com/kninetimmy/orch/internal/question"
	"github.com/kninetimmy/orch/internal/run"
)

// pluginManifest is the strict shape of .claude-plugin/plugin.json.
type pluginManifest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Version     string `json:"version"`
	Author      struct {
		Name string `json:"name"`
	} `json:"author"`
}

// hookEntry is one `hooks` array element under a matcher.
type hookEntry struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout,omitempty"`
}

// hookMatcher is one PreToolUse/SessionStart array element.
type hookMatcher struct {
	Matcher string      `json:"matcher"`
	Hooks   []hookEntry `json:"hooks"`
}

// hooksManifest is the strict shape of hooks/hooks.json.
type hooksManifest struct {
	Hooks struct {
		PreToolUse       []hookMatcher `json:"PreToolUse"`
		PostToolUse      []hookMatcher `json:"PostToolUse"`
		UserPromptSubmit []hookMatcher `json:"UserPromptSubmit"`
		PreCompact       []hookMatcher `json:"PreCompact"`
		SessionStart     []hookMatcher `json:"SessionStart"`
	} `json:"hooks"`
}

// decodeStrict parses path into v with DisallowUnknownFields, so an
// unexpected key in either manifest fails the test instead of silently
// passing through.
func decodeStrict(t *testing.T, path string, v any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
}

func TestShippedRolesHaveProportionateRiskGuidance(t *testing.T) {
	adaptertest.CheckProportionateRiskGuidance(t, ".md")
}

func TestPluginManifestStrict(t *testing.T) {
	var m pluginManifest
	decodeStrict(t, ".claude-plugin/plugin.json", &m)
	if m.Name != "orch" {
		t.Errorf("name = %q, want orch", m.Name)
	}
	if m.Description == "" {
		t.Error("description is empty")
	}
	if m.Version != "0.13.3" {
		t.Errorf("version = %q, want 0.13.3", m.Version)
	}
	if m.Author.Name == "" {
		t.Error("author.name is empty")
	}
}

func loadHooksManifest(t *testing.T) hooksManifest {
	t.Helper()
	var m hooksManifest
	decodeStrict(t, "hooks/hooks.json", &m)
	return m
}

func allHookMatchers(m hooksManifest) [][]hookMatcher {
	return [][]hookMatcher{m.Hooks.PreToolUse, m.Hooks.PostToolUse, m.Hooks.UserPromptSubmit, m.Hooks.PreCompact, m.Hooks.SessionStart}
}

func TestHooksManifestStrict(t *testing.T) {
	m := loadHooksManifest(t)
	if len(m.Hooks.PreToolUse) == 0 {
		t.Fatal("hooks.json has no PreToolUse entries")
	}
	if len(m.Hooks.SessionStart) == 0 {
		t.Fatal("hooks.json has no SessionStart entries")
	}
	for _, event := range allHookMatchers(m) {
		for _, matcher := range event {
			if len(matcher.Hooks) == 0 {
				t.Errorf("matcher %q has no hooks", matcher.Matcher)
			}
			for _, h := range matcher.Hooks {
				if h.Type != "command" {
					t.Errorf("matcher %q: hook type = %q, want command", matcher.Matcher, h.Type)
				}
				if strings.TrimSpace(h.Command) == "" {
					t.Errorf("matcher %q: empty command", matcher.Matcher)
				}
			}
		}
	}
}

// TestMatcherGuardParity pins the PreToolUse matcher's tool_name set
// against the exact set internal/guard's Claude PreToolUse handling
// accepts, in both directions: the matcher must name every guard-handled
// tool, and name nothing else (guard denies any other tool_name, so
// broadening the matcher would hard-deny it at the hook, never reaching
// guard's own decision).
func TestMatcherGuardParity(t *testing.T) {
	m := loadHooksManifest(t)
	if len(m.Hooks.PreToolUse) != 1 {
		t.Fatalf("PreToolUse has %d entries, want exactly 1", len(m.Hooks.PreToolUse))
	}
	adaptertest.CheckMatcherEqualsGuardTools(t, m.Hooks.PreToolUse[0].Matcher, guard.ClaudeTools())
}

func TestHookCommandsPortable(t *testing.T) {
	m := loadHooksManifest(t)
	var commands []string
	for _, event := range allHookMatchers(m) {
		for _, matcher := range event {
			for _, h := range matcher.Hooks {
				commands = append(commands, h.Command)
			}
		}
	}
	adaptertest.CheckHookCommandPortability(t, commands)
}

// TestHookCommandsPinnedToBinaryVerbs drift-pins the hook commands to the
// exact orch verbs they invoke, so a rename of either verb breaks this
// test instead of silently divorcing the plugin from the binary.
func TestHookCommandsPinnedToBinaryVerbs(t *testing.T) {
	m := loadHooksManifest(t)
	if got := m.Hooks.PreToolUse[0].Hooks[0].Command; got != "orch guard claude" {
		t.Errorf("PreToolUse command = %q, want %q", got, "orch guard claude")
	}
	if got := m.Hooks.SessionStart[0].Hooks[0].Command; got != "orch hook claude session-start" {
		t.Errorf("SessionStart command = %q, want %q", got, "orch hook claude session-start")
	}
	// Grant hooks: context-check on both mid-session events, and pre-compact
	// only on automatic compaction (manual /compact must stay unhooked).
	for event, matchers := range map[string][]hookMatcher{"PostToolUse": m.Hooks.PostToolUse, "UserPromptSubmit": m.Hooks.UserPromptSubmit} {
		if len(matchers) != 1 || len(matchers[0].Hooks) != 1 || matchers[0].Hooks[0].Command != "orch hook claude context-check" {
			t.Errorf("%s hooks = %+v, want exactly one %q", event, matchers, "orch hook claude context-check")
		}
	}
	if pc := m.Hooks.PreCompact; len(pc) != 1 || pc[0].Matcher != "auto" || len(pc[0].Hooks) != 1 || pc[0].Hooks[0].Command != "orch hook claude pre-compact" {
		t.Errorf("PreCompact hooks = %+v, want one auto-matched %q", pc, "orch hook claude pre-compact")
	}
}

// parseFrontmatter extracts the "key: value" lines between the first
// two "---" delimiter lines of path with a simple line scan — no YAML
// dependency. Every agent frontmatter value in this plugin is a
// single-line scalar, so a naive split on the first ":" per line is
// exact; a multi-line YAML block scalar would not decode correctly
// here, which is why the agent bodies below are written to avoid one.
func parseFrontmatter(t *testing.T, path string) map[string]string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	lines := strings.Split(string(data), "\n")
	if len(lines) < 2 || strings.TrimSpace(lines[0]) != "---" {
		t.Fatalf("%s: does not start with a --- frontmatter delimiter", path)
	}
	fields := map[string]string{}
	for _, line := range lines[1:] {
		if strings.TrimSpace(line) == "---" {
			return fields
		}
		idx := strings.Index(line, ":")
		if idx < 0 {
			t.Fatalf("%s: frontmatter line %q has no key:value separator", path, line)
		}
		fields[strings.TrimSpace(line[:idx])] = strings.TrimSpace(line[idx+1:])
	}
	t.Fatalf("%s: frontmatter is never closed with a second --- delimiter", path)
	return nil
}

// splitCSV splits a comma-separated frontmatter value (e.g. the tools
// list) into trimmed, non-empty entries.
func splitCSV(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// agentSpec is the committed §10 Claude profile for one agents/*.md
// role's Claude-specific fields not already covered by
// adaptertest.Profile: its exact tool set. Profile("claude") pins the
// model directly, and each definition's frontmatter pins its effort too,
// which the render byte-identity tests in internal/agents check.
type agentSpec struct {
	tools []string
}

// agentRoster is the full five-agent Claude profile this plugin ships.
// Profile("claude") also carries a "reviewer-safe" entry, matched here by
// orch-reviewer-safe: Claude Code's Task tool model parameter only takes
// coarse tier aliases (sonnet/opus/haiku/fable), so a per-spawn override
// cannot express a routed selection. A separate named agent is shipped
// because its definition carries its own system prompt (the safe-downgrade
// instructions) and a distinct name this frontmatter-match rule can verify —
// its frontmatter pins the review_downgrade effort, which can differ from
// the full reviewer's.
var agentRoster = map[string]agentSpec{
	"orch-scout":         {tools: []string{"Read", "Grep", "Glob", "WebFetch", "WebSearch"}},
	"orch-implementer":   {tools: []string{"Read", "Grep", "Glob", "Edit", "Write", "NotebookEdit", "Bash"}},
	"orch-specialist":    {tools: []string{"Read", "Grep", "Glob", "Edit", "Write", "NotebookEdit", "Bash"}},
	"orch-reviewer":      {tools: []string{"Read", "Grep", "Glob", "Bash"}},
	"orch-reviewer-safe": {tools: []string{"Read", "Grep", "Glob", "Bash"}},
}

// writeExcludedAgents are the roles that must never carry a write tool
// (PRD-adjacent read-only-by-construction requirement): scout because it
// only ever investigates, reviewer and reviewer-safe because "you did
// not write this change" is enforced by their tool list, not just their
// prompt.
var writeExcludedAgents = map[string]bool{"orch-scout": true, "orch-reviewer": true, "orch-reviewer-safe": true}

// writeTools are the four tools the PreToolUse guard hook mediates; a
// read-only agent must list none of them.
var writeTools = []string{"Write", "Edit", "MultiEdit", "NotebookEdit"}

// TestAgentFrontmatter validates every agents/*.md file against the
// committed §10 Claude profile: all five agents exist with a complete
// frontmatter, scout, reviewer, and reviewer-safe exclude every write
// tool, no agent lists Task or an mcp__ tool (memhub writes are
// Architect-only policy; banning mcp__ removes a direct memhub write
// surface but does not by itself make a Bash-carrying agent
// memhub-incapable, since memhub is an external CLI), and models match
// adaptertest.Profile("claude") for their role exactly.
func TestAgentFrontmatter(t *testing.T) {
	profile := adaptertest.Profile("claude")
	for name, want := range agentRoster {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join("agents", name+".md")
			fm := parseFrontmatter(t, path)

			if fm["name"] != name {
				t.Errorf("name = %q, want %q", fm["name"], name)
			}
			if fm["description"] == "" {
				t.Error("description is empty")
			}
			if fm["tools"] == "" {
				t.Fatal("tools is empty")
			}

			role := strings.TrimPrefix(name, "orch-")
			roleSpec, ok := profile[role]
			if !ok {
				t.Fatalf("no adaptertest.Profile(\"claude\") entry for role %q", role)
			}
			if fm["model"] != roleSpec.Model {
				t.Errorf("model = %q, want %q", fm["model"], roleSpec.Model)
			}

			tools := splitCSV(fm["tools"])
			toolSet := make(map[string]bool, len(tools))
			for _, tool := range tools {
				toolSet[tool] = true
				if tool == "Task" {
					t.Error("tools list includes Task; no agent may spawn its own subagents")
				}
				if strings.HasPrefix(tool, "mcp__") {
					t.Errorf("tools list includes mcp__ tool %q; memhub writes are Architect-only", tool)
				}
			}
			wantTools := append([]string(nil), want.tools...)
			sort.Strings(wantTools)
			gotTools := append([]string(nil), tools...)
			sort.Strings(gotTools)
			if len(gotTools) != len(wantTools) {
				t.Errorf("tools = %v, want exactly %v", tools, want.tools)
			} else {
				for i := range gotTools {
					if gotTools[i] != wantTools[i] {
						t.Errorf("tools = %v, want exactly %v", tools, want.tools)
						break
					}
				}
			}

			if writeExcludedAgents[name] {
				for _, forbidden := range writeTools {
					if toolSet[forbidden] {
						t.Errorf("%s tools include %q, a write tool it must never have", name, forbidden)
					}
				}
			}
		})
	}
}

// reviewerCoverageInstruction and reviewerVerdictGroundsInstruction are
// the two prose anchors the reviewer agents' "## Report" section must
// carry: the finding stage is about coverage, not a severity filter,
// and the approve/request-changes verdict is a separate judgment whose
// grounds are not closed over the acceptance criteria. The verdict
// anchor names a failing required test and a weakened security boundary
// explicitly, because both earlier forms — "applies only when a finding
// blocks an acceptance criterion" (issue #117) and "applies on exactly
// two grounds" (PR #147) — left a severe defect touching no criterion
// reportable but non-blocking, so a reviewer that found one filed it and
// approved. Neither anchor includes the backtick-quoted
// `request-changes` token itself, so a formatting change around that
// token doesn't make this check brittle.
const reviewerCoverageInstruction = "this stage is about coverage, not filtering"
const reviewerVerdictGroundsInstruction = "is not confined to findings that block an acceptance criterion: a required test that fails, a security boundary the change weakens, and any defect of comparable severity are each grounds on their own, even when no acceptance criterion names the area they sit in"

// TestReviewerReportsCoverageAndVerdictGrounds checks the two reviewer
// agent files directly by stem, not via agentRoster: agentRoster is a
// name-keyed map iterated by TestAgentFrontmatter, so a file it doesn't
// list would go unchecked there, and a body-content assertion has
// nothing to do with the tools/model fields that map exists for. This
// mechanically guards the coverage-not-filtering and verdict-grounds
// instructions instead of leaving them as prose a future reader must
// re-verify by hand.
func TestReviewerReportsCoverageAndVerdictGrounds(t *testing.T) {
	for _, stem := range []string{"orch-reviewer", "orch-reviewer-safe"} {
		t.Run(stem, func(t *testing.T) {
			path := filepath.Join("agents", stem+".md")
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}
			content := adaptertest.NormalizeWhitespace(string(data))
			if !strings.Contains(content, reviewerCoverageInstruction) {
				t.Errorf("%s: missing coverage instruction %q", path, reviewerCoverageInstruction)
			}
			if !strings.Contains(content, adaptertest.NormalizeWhitespace(reviewerVerdictGroundsInstruction)) {
				t.Errorf("%s: missing verdict-grounds instruction %q", path, reviewerVerdictGroundsInstruction)
			}
		})
	}
}

// executorWaitInstructions pin the Verification evidence guidance that keeps
// a Claude executor from leaving a polling loop running after it reports
// back (issue #334): Claude Code moves a command that outlives its Bash
// timeout to the background instead of killing it.
var executorWaitInstructions = []string{
	"Run each check in the foreground with a Bash timeout long enough for it to finish",
	"A command that outlives its timeout is moved to the background rather than killed",
	"Never write an until or while loop that waits on a condition",
	"If a check has to run with run_in_background, wait for that command's completion notification before reporting back",
}

func TestExecutorsTellHowToWaitOnLongChecks(t *testing.T) {
	for _, stem := range []string{"orch-implementer", "orch-specialist"} {
		t.Run(stem, func(t *testing.T) {
			path := filepath.Join("agents", stem+".md")
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}
			content := adaptertest.NormalizeWhitespace(string(data))
			for _, phrase := range executorWaitInstructions {
				if !strings.Contains(content, adaptertest.NormalizeWhitespace(phrase)) {
					t.Errorf("%s: missing wait instruction %q", path, phrase)
				}
			}
		})
	}
}

// skillGlob is the pattern every shared skill-drift check in this
// package scans.
const skillGlob = "skills/*/SKILL.md"

const deliverySkillPath = "skills/orch-delivery/SKILL.md"
const architectSkillPath = "skills/orch-architect/SKILL.md"
const setupSkillPath = "skills/orch-setup/SKILL.md"

func TestSkillOrchRunVerbsAreReal(t *testing.T) {
	adaptertest.CheckRunVerbTokens(t, skillGlob)
}

func TestSkillStatementLiteralsPinnedToRunConstants(t *testing.T) {
	adaptertest.CheckStatementLiterals(t, skillGlob)
}

// grantsPath is the grant guidance file; it is not a SKILL.md, so skillGlob
// does not reach it.
const grantsPath = "skills/orch-delivery/GRANTS.md"
const grantsGlob = "skills/*/GRANTS.md"

func TestGrantsOrchRunVerbsAreReal(t *testing.T) {
	adaptertest.CheckRunVerbTokens(t, grantsGlob)
}

// TestGrantsStatementLiteralsPinnedToEngineConstants requires every
// "statement" literal GRANTS.md quotes to equal an engine constant, and every
// grant constant to be quoted, so renaming one in the engine fails here.
func TestGrantsStatementLiteralsPinnedToEngineConstants(t *testing.T) {
	data, err := os.ReadFile(grantsPath)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		grant.ApprovalStatement:         "grant.ApprovalStatement",
		run.GrantApprovalStatement:      "run.GrantApprovalStatement",
		run.GrantMergeApprovalStatement: "run.GrantMergeApprovalStatement",
	}
	seen := map[string]bool{}
	for _, m := range regexp.MustCompile(`"statement":\s*"([a-z-]+)"`).FindAllStringSubmatch(string(data), -1) {
		if _, ok := want[m[1]]; !ok {
			t.Errorf("%s: statement literal %q equals no grant statement constant", grantsPath, m[1])
		}
		seen[m[1]] = true
	}
	for literal, name := range want {
		if !seen[literal] {
			t.Errorf("%s does not quote the statement literal for %s (%q)", grantsPath, name, literal)
		}
	}
}

func TestGrantActivationExampleMatchesEngine(t *testing.T) {
	data, err := os.ReadFile(grantsPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, block := range strings.Split(string(data), "```") {
		example, ok := strings.CutPrefix(block, "json")
		if !ok || !strings.Contains(example, run.GrantApprovalStatement) {
			continue
		}
		checkout, err := json.Marshal(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		example = strings.Replace(example, `"/absolute/path/to/primary"`, string(checkout), 1)
		if _, err := run.DecodeActivation([]byte(example)); err != nil {
			t.Fatalf("grant plan activation example does not match the engine: %v", err)
		}
		return
	}
	t.Fatal("missing grant plan activation JSON example")
}

// TestGrantsSubcommandsAreReal runs every `orch grant <sub>` GRANTS.md names
// against an empty directory: the CLI answers an unsupported subcommand with
// a usage error and a real one with anything else. The directory is not a
// repository, so no real grant can be touched.
func TestGrantsSubcommandsAreReal(t *testing.T) {
	data, err := os.ReadFile(grantsPath)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(sub string) int {
		var out, errOut bytes.Buffer
		return cli.Run([]string{"grant", sub}, cli.Env{RepoRoot: t.TempDir(), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut})
	}
	if got := exec("no-such-subcommand"); got != cli.ExitUsage {
		t.Fatalf("an unsupported grant subcommand exits %d, want %d; the subcommand check cannot tell real from unreal", got, cli.ExitUsage)
	}
	named := map[string]bool{}
	for _, m := range regexp.MustCompile(`orch grant ([a-z-]+)`).FindAllStringSubmatch(string(data), -1) {
		named[m[1]] = true
	}
	// The subcommands the guidance depends on, whatever else it names.
	for _, sub := range []string{"preview", "create", "revoke", "relay"} {
		if !named[sub] {
			t.Errorf("%s never names `orch grant %s`", grantsPath, sub)
		}
	}
	for sub := range named {
		if got := exec(sub); got == cli.ExitUsage {
			t.Errorf("%s names `orch grant %s`, which the CLI rejects as an unsupported subcommand", grantsPath, sub)
		}
	}
}

// TestSkillsPointToGrants requires both skills to send the reader to
// GRANTS.md and to say that without a grant the gates stay with the user.
func TestSkillsPointToGrants(t *testing.T) {
	for _, path := range []string{deliverySkillPath, architectSkillPath} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		content := adaptertest.NormalizeWhitespace(string(data))
		if !strings.Contains(content, "GRANTS.md") {
			t.Errorf("%s does not point to GRANTS.md", path)
		}
		if !strings.Contains(content, "or when the user asks to set one up") {
			t.Errorf("%s does not say GRANTS.md also covers setting up a grant", path)
		}
		if !strings.Contains(content, "Without an active grant every gate stays with the user exactly as") {
			t.Errorf("%s does not say that without a grant every gate stays with the user", path)
		}
	}
}

func TestDeliverySkillHasPlanGateOptions(t *testing.T) {
	adaptertest.CheckPlanGateOptions(t, deliverySkillPath)
}

func TestDeliverySkillHasMergeGateOptions(t *testing.T) {
	adaptertest.CheckMergeGateOptions(t, deliverySkillPath)
}

func TestSetupSkillHasTerminalForms(t *testing.T) {
	adaptertest.CheckSetupTerminalForms(t, setupSkillPath)
}

// surveyPath is the protected-paths survey methodology the setup skill ships.
const surveyPath = "skills/orch-setup/PROTECTED_PATHS_SURVEY.md"

// TestSurveyMethodologyVersionMatchesBinary fails when the shipped survey
// states another version than the binary approves protected lists under.
// Admission changes that could leave older lists under-protecting need a
// version bump; prose changes do not necessarily change the methodology.
func TestSurveyMethodologyVersionMatchesBinary(t *testing.T) {
	data, err := os.ReadFile(surveyPath)
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^Survey methodology version: (\d+)\r?$`).FindStringSubmatch(string(data))
	if m == nil {
		t.Fatalf("%s does not state a line %q", surveyPath, "Survey methodology version: N")
	}
	if got, want := m[1], strconv.Itoa(config.SurveyMethodologyVersion); got != want {
		t.Errorf("%s states methodology version %s, the binary's is %s", surveyPath, got, want)
	}
	content := strings.ToLower(adaptertest.NormalizeWhitespace(string(data)))
	for _, category := range []string{
		"trust and security boundaries", "persistence and schema", "cryptography and secrets handling",
		"locking and concurrency primitives", "the repository's own policy or enforcement code",
		"release and install tooling", "public api and wire contracts", "destructive data paths",
	} {
		if !strings.Contains(content, category) {
			t.Errorf("%s does not cover %q", surveyPath, category)
		}
	}
}

// These are document-contract pins, not evidence that a model follows them.
func TestSurveyMethodologyStatesInstructionAndArchitectContract(t *testing.T) {
	data, err := os.ReadFile(surveyPath)
	if err != nil {
		t.Fatal(err)
	}
	content := adaptertest.NormalizeWhitespace(string(data))
	for _, want := range []string{
		"Loaded agent operating instructions meet (a)",
		"skills, command instructions, source templates",
		"Descriptive documentation alone does not qualify",
		"alternative executable mutation routes",
		"the user's delegation policy already authorizes them",
		"Otherwise the Architect performs the same survey",
		"drop every entry already covered by the floor, including a file inside a floored directory",
		"The Architect runs the Git checks after combining the reports",
		"untracked and not ignored",
		"`git rev-list --first-parent --count HEAD`",
		"at least 101 first-parent commits",
		"`git rev-list --count HEAD -- <path>`",
		"`git rev-list --count HEAD -- <path> <path> ...`",
		"the actual denominator for every per-path and combined cost",
		"A bare release tag, version bump or manual deploy does not show what ships",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("%s does not say %q", surveyPath, want)
		}
	}
}

func TestSurveyAnswerExampleMatchesQuestionWire(t *testing.T) {
	data, err := os.ReadFile(surveyPath)
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(strings.ReplaceAll(string(data), "\r\n", "\n"), "For example:\n\n```json\n")
	if !ok {
		t.Fatal("survey has no answer-set example")
	}
	example, _, ok := strings.Cut(rest, "\n```")
	if !ok {
		t.Fatal("survey answer-set example is not closed")
	}
	answers, err := question.DecodeAnswers([]byte(example))
	if err != nil {
		t.Fatalf("survey example is not a valid AnswerSet: %v", err)
	}
	var entries []config.ProtectedPath
	if err := json.Unmarshal([]byte(answers.Answers["protected.paths"]), &entries); err != nil {
		t.Fatalf("protected.paths is not JSON array text: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("survey example has %d entries, want 1", len(entries))
	}
	if err := config.CheckProtectedPath(entries[0]); err != nil {
		t.Fatalf("survey example has an invalid protected entry: %v", err)
	}
}

// TestSetupSkillProtectedPathsInstructions pins the protected-paths question's
// written survey, presentation and answer-encoding contract, not live behavior.
func TestSetupSkillProtectedPathsInstructions(t *testing.T) {
	data, err := os.ReadFile(setupSkillPath)
	if err != nil {
		t.Fatal(err)
	}
	content := adaptertest.NormalizeWhitespace(string(data))
	for _, want := range []string{
		"PROTECTED_PATHS_SURVEY.md",
		"If the user's delegation policy already authorizes `orch-scout` subagents",
		"Otherwise perform the same survey as the Architect",
		"The Architect runs tracking checks and Git commit counts",
		"Present each proposed entry with its one-line reason, the test it meets, its file evidence and tracking status",
		"empty categories, near misses the user may promote, every destructive entry point with its ruling, and unresolved items",
		"combined cost with the actual denominator",
		"Let the user add entries, drop entries, or defer before you submit anything",
		"as a string containing JSON array text",
		"Never put a JSON array directly in `AnswerSet.answers`",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("%s does not say %q", setupSkillPath, want)
		}
	}
}

func TestSetupSkillPagesLargeOptionSets(t *testing.T) {
	adaptertest.CheckSetupOptionPagination(t, setupSkillPath)
}

func TestDeliverySkillHasRoutedSelectionCue(t *testing.T) {
	adaptertest.CheckRoutedSelectionCue(t, deliverySkillPath)
}

func TestSelectionWireVersionsMatchEngine(t *testing.T) {
	adaptertest.CheckSelectionWireVersions(t, deliverySkillPath, architectSkillPath)
}

func TestNamedReviewRiskGuidance(t *testing.T) {
	adaptertest.CheckNamedReviewRiskGuidance(t, deliverySkillPath,
		filepath.Join("agents", "orch-reviewer.md"), filepath.Join("agents", "orch-reviewer-safe.md"))
}

// TestAgentsHaveRefGuidance holds every shipped reviewer to resolving the
// PR head without FETCH_HEAD, and every executor and reviewer to measuring
// whole-branch claims against the live base rather than a local base branch.
func TestAgentsHaveRefGuidance(t *testing.T) {
	reviewers := []string{
		filepath.Join("agents", "orch-reviewer.md"),
		filepath.Join("agents", "orch-reviewer-safe.md"),
	}
	adaptertest.CheckReviewerHeadRefGuidance(t, reviewers...)
	adaptertest.CheckBranchScopeBaseGuidance(t, append(reviewers,
		filepath.Join("agents", "orch-implementer.md"),
		filepath.Join("agents", "orch-specialist.md"),
	)...)
}

func TestDeliverySkillHasBranchScopeVerificationGuidance(t *testing.T) {
	adaptertest.CheckBranchScopeVerificationGuidance(t, deliverySkillPath)
}

// TestDeliverySkillObservationExamplesParse holds every ```json observation
// block in the delivery skill to the engine's observation parser, so an
// example the recorder would reject cannot ship.
func TestDeliverySkillObservationExamplesParse(t *testing.T) {
	data, err := os.ReadFile(deliverySkillPath)
	if err != nil {
		t.Fatal(err)
	}
	blocks := regexp.MustCompile("(?s)```json observation\n(.*?)\n```").FindAllSubmatch(data, -1)
	if len(blocks) == 0 {
		t.Fatalf("%s shows no ```json observation example", deliverySkillPath)
	}
	for i, b := range blocks {
		if _, err := metrics.ParseObservation(b[1]); err != nil {
			t.Errorf("observation example %d rejected by the engine parser: %v", i+1, err)
		}
	}
}

// TestBlastRadiusCriterionGuidance holds this host's delivery skill and
// both shipped reviewer definitions to the criterion the engine
// contributes to a risk-domain issue. The pin is two-sided (see
// adaptertest.CheckBlastRadiusCriterionGuidance): rewording
// run.BlastRadiusCriterion fails it just as deleting the instruction
// here does, so the standard the binary imposes and the prose telling
// the executor and reviewer about it cannot drift apart.
func TestBlastRadiusCriterionGuidance(t *testing.T) {
	adaptertest.CheckBlastRadiusCriterionGuidance(t,
		deliverySkillPath,
		filepath.Join("agents", "orch-reviewer.md"),
		filepath.Join("agents", "orch-reviewer-safe.md"),
	)
}

// These statements keep a wrong acceptance criterion reachable, keep the
// plan gate from writing one no evidence can settle, and route a rejected
// criterion to the human inside the review call rather than through a
// second verb or the ordinary executor fix cycle. Each phrase is pinned
// without its surrounding punctuation or em dashes, so a prose reflow
// stays possible while deleting the statement fails.
//
// A pin catches deletion or rewording of the words, and nothing more: no
// check here can observe whether a reviewer or Architect actually obeys
// the statement it pins.
const observableOutcomeCriterionGuidance = "An acceptance criterion describes an observable outcome, and never names a function, a control-flow step, or a validity notion the change is expected to introduce"
const unproducibleEvidenceCriterionGuidance = "A criterion requiring evidence the repository cannot produce is not a valid criterion"
const reviewerWrongCriterionGuidance = "You may return `request-changes` on the ground that an acceptance criterion is itself wrong"
const reviewerAddedCodeNecessityGuidance = "Before you request a change that adds code, establish that the added code needs to exist at all"
const reviewerWrongCriterionHumanGuidance = "Mark it `wrong acceptance criterion` and state the rejected criterion and reason in the consolidated report so the Architect can surface the rejected criterion and reason to the human"
const reviewerProxyEvidenceGuidance = "A criterion is also wrong when the only evidence available for it is a proxy for what it asked. A criterion requiring a check on how an LLM agent routes, what it decides, or how it behaves is the standing instance"
const reviewerPerCriterionObservationGuidance = "Judge each acceptance criterion by number, one at a time. For each, state the specific observation that satisfies it"
const reviewJudgmentsGuidance = "`judgments` is required and carries exactly one entry per acceptance criterion the issue holds"
const reviewApproveRequiresAllSatisfied = "A `verdict` of `approve` is accepted only when every criterion is judged `satisfied`"
const wrongCriterionInReviewCallGuidance = "A criterion judged `wrong` is the needs-human outcome, and this one `orch run review` call makes it"
const wrongCriterionNoSecondVerbGuidance = "do not call `orch run escalate` for it and do not resume the executor"
const wrongCriterionHumanGuidance = "surface the rejected criterion and reason to the human"
const codeFindingFixCycleGuidance = "A `request-changes` based on a code finding resumes the same executor in the **same worktree** on the same branch: it fixes and pushes, then a **fresh** reviewer is spawned"

// removedWrongCriterionEscalationGuidance is the instruction the v2
// review verb made false: it told the Architect to record the review and
// then call `orch run escalate` by hand, when `orch run review` now
// blocks the issue and flags it needs-human inside the same call. It is
// asserted absent, not present, so restoring the by-hand escalation step
// fails this test.
const removedWrongCriterionEscalationGuidance = "A `request-changes` report with a `wrong acceptance criterion` is not an executor fix cycle"

// TestDeliverySkillAndReviewersHaveWrongCriterionGuidance checks the
// Delivery per-criterion judgment contract, the wrong-criterion/fix-cycle
// split, and both reviewer definitions. Like
// TestReviewerReportsCoverageAndVerdictGrounds above, the reviewer files
// are addressed by stem rather than through agentRoster, whose job is the
// tools/model frontmatter. Comparison ignores hard wraps. It fails when a
// pinned statement is deleted or reworded; it cannot tell whether any
// agent that reads the statement follows it.
func TestDeliverySkillAndReviewersHaveWrongCriterionGuidance(t *testing.T) {
	data, err := os.ReadFile(deliverySkillPath)
	if err != nil {
		t.Fatalf("read %s: %v", deliverySkillPath, err)
	}
	skill := adaptertest.NormalizeWhitespace(string(data))
	for _, phrase := range []string{
		observableOutcomeCriterionGuidance,
		unproducibleEvidenceCriterionGuidance,
		reviewJudgmentsGuidance,
		reviewApproveRequiresAllSatisfied,
		wrongCriterionInReviewCallGuidance,
		wrongCriterionNoSecondVerbGuidance,
		wrongCriterionHumanGuidance,
		codeFindingFixCycleGuidance,
	} {
		if !strings.Contains(skill, adaptertest.NormalizeWhitespace(phrase)) {
			t.Errorf("%s does not contain wrong-criterion guidance %q", deliverySkillPath, phrase)
		}
	}
	if strings.Contains(skill, adaptertest.NormalizeWhitespace(removedWrongCriterionEscalationGuidance)) {
		t.Errorf("%s still instructs a by-hand escalation after a wrong-criterion review: %q", deliverySkillPath, removedWrongCriterionEscalationGuidance)
	}
	for _, stem := range []string{"orch-reviewer", "orch-reviewer-safe"} {
		t.Run(stem, func(t *testing.T) {
			path := filepath.Join("agents", stem+".md")
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}
			content := adaptertest.NormalizeWhitespace(string(data))
			for _, phrase := range []string{
				reviewerWrongCriterionGuidance,
				reviewerAddedCodeNecessityGuidance,
				reviewerWrongCriterionHumanGuidance,
				reviewerProxyEvidenceGuidance,
				reviewerPerCriterionObservationGuidance,
			} {
				if !strings.Contains(content, adaptertest.NormalizeWhitespace(phrase)) {
					t.Errorf("%s: missing reviewer guidance %q", path, phrase)
				}
			}
		})
	}
}

// frontmatterMatchRuleSentence is the exact phrase
// orch-delivery/SKILL.md must state: Claude Code's Task tool model
// parameter is a coarse tier-alias enum (sonnet/opus/haiku/fable), so
// no per-spawn override can express an exact routed version — only an
// a project agent definition's frontmatter pins one — and a routed
// selection matching no project frontmatter must stop and tell the
// human rather than silently spawning a mismatched agent.
const frontmatterMatchRuleSentence = "stop and tell the human"

// TestDeliverySkillStatesFrontmatterMatchRule is this adapter's twin of
// the Codex adapter's TestDeliverySkillStatesTOMLMatchRule: the no-match
// escalation rule must be stated verbatim, not just implied. Both spawn
// steps carry it — the executor spawn and the reviewer spawn — so the
// phrase is required at least twice, not merely present somewhere. The
// count runs on whitespace-normalized text on both sides (via
// adaptertest.NormalizeWhitespace), so a site the markdown hard-wraps
// across a line break still counts.
func TestDeliverySkillStatesFrontmatterMatchRule(t *testing.T) {
	data, err := os.ReadFile(deliverySkillPath)
	if err != nil {
		t.Fatalf("read %s: %v", deliverySkillPath, err)
	}
	content := adaptertest.NormalizeWhitespace(string(data))
	phrase := adaptertest.NormalizeWhitespace(frontmatterMatchRuleSentence)
	if got := strings.Count(content, phrase); got < 2 {
		t.Errorf("%s contains the verbatim phrase %q %d time(s), want it at both the executor and reviewer spawn steps",
			deliverySkillPath, frontmatterMatchRuleSentence, got)
	}
}
