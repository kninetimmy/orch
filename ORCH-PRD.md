# Orch Product Requirements Document

- Status: Draft for future implementation
- Last updated: 2026-08-17
- Intended implementation context: A new memhub-enabled repository

## 1. Product summary

Orch is a cross-host development orchestrator for Claude Code, Codex CLI, and OpenCode V2. It keeps a
frontier model in the Architect role while routing exploration, implementation, specialist work,
and review to explicitly configured models with appropriate reasoning levels.

Orch reduces unnecessary frontier-model usage without weakening development discipline. Every
tracked repository mutation must use an issue, isolated feature worktree, pull request,
independent review, CI or explicit targeted verification, and human-approved merge. Before
autonomy grants (#353) a person approved every merge; now a merge may instead be approved by an
active autonomy grant the user created, on a Claude Code run that grant activated and only past
the grant's stops (§8), and the record names the grant, never a person.

## 2. Problem

Using the same frontier model for architecture, file lookup, routine implementation, and review
is wasteful. Existing orchestration approaches, including the first
`fable-sonnet-orchestrator-kit` attempt, prove that delegation works, but they have limitations:

- Models and effort levels are hard-coded.
- Provider model names are conflated with task roles.
- Exploration remains in the expensive main context.
- Codex, Claude, and OpenCode implementations must not duplicate workflow logic.
- GitHub and worktree enforcement is shell- and hook-heavy.
- Configuration lacks a native per-repository interview.
- Workflow failure is sometimes fail-open.
- Host-specific implementations can drift.

## 3. Goals

Orch must:

- Keep planning, architecture, routing, and final judgment with a frontier Architect.
- Delegate read-only exploration without polluting the Architect context.
- Delegate implementation according to difficulty and risk.
- Support exact model-version and host-native execution-profile selection per role.
- Provide native arrow-key configuration dialogs inside Claude Code and Codex CLI, and native configuration dialogs inside OpenCode V2.
- Require the complete Delivery workflow for every tracked-file mutation.
- Enforce Assist mode as read-only.
- Work independently with Claude Code, Codex CLI, OpenCode V2, or any combination.
- Maintain behavioral parity through a shared cross-platform core.
- Integrate with memhub when present.
- Recover safely from interrupted sessions without losing work.
- Keep all merge decisions human-controlled. Before autonomy grants (#353) each merge decision
  was a person's; now a person may delegate merge decisions to an autonomy grant they create,
  bounded by its expiry, limits and stops (§8), and can revoke it at any time.

## 4. Non-goals for v1

- IDE-extension or desktop-app integration.
- GitLab, Bitbucket, or other Git forges.
- Automatic merging. An autonomy grant (§8) does not change this: a grant merge is an explicit,
  bounded delegation a person created, recorded against the grant, not a merge-when-green rule.
- Direct edits to `main`.
- Emergency workflow-bypass commands.
- Moving model aliases as canonical configuration.
- Outbound telemetry.
- Recursive worker delegation.
- Transfer of an active Delivery run between hosts.
- Automated A/B evaluation of write-producing agents.
- Choosing the shared core's implementation language in this PRD.

## 5. Supported environments

- Codex CLI.
- Claude Code CLI.
- OpenCode V2 beta API. Before project-scoped catalog discovery it was pinned to
  `opencode2 v0.0.0-beta-17498` without a model/location contract; that behavior no longer
  holds. The minimum runtime is now `opencode2 v0.0.0-beta-18314`; newer numeric beta
  builds are supported only while exactly one `orch.delivery` plugin and the
  repository-scoped, returned-location-validated model catalog contract pass doctor.
  The npm SDK remains exactly pinned to `@opencode-ai/plugin`
  `0.0.0-beta-18314`, and the live smoke to `opencode2 v0.0.0-beta-18314`, to prove
  that floor.
- Windows, macOS, and Linux.
- GitHub through authenticated `gh`.
- Git repositories with isolated worktree support.

Assist mode may operate without a GitHub remote. Delivery mode fails closed unless GitHub,
authentication, repository state, and worktree prerequisites pass validation.

## 6. Architecture

Orch consists of a shared cross-platform core and three thin host adapters.

### Shared core

The shared core owns:

- Configuration parsing and validation.
- Assist/Delivery state.
- Exclusive Delivery-run locking.
- Safe path and worktree containment checks.
- Git and GitHub operations.
- Issue and PR manifests.
- Routing records and escalation state.
- Resume, abort, recovery, and cleanup.
- Memhub invocation.
- Optional local metrics.
- Cross-host compatibility validation.

### Host adapters

Codex, Claude, and OpenCode adapters own:

- Native structured-question dialogs.
- Session lifecycle integration.
- Architect instructions.
- Subagent spawning and monitoring.
- Host-specific model and execution-profile configuration.
- Translation of host events into shared-core transitions.

The detailed state machine must not be independently reimplemented in Markdown skills or
platform-specific shell scripts.

## 7. Operating modes

### Assist mode

Assist is the default state.

- The Architect and Scouts may inspect and explain.
- Scouts may run concurrently.
- Repository mutation is mechanically denied.
- A request that would change any tracked file triggers read-only planning.
- Declining a Delivery plan leaves the repository in Assist.

Tracked files include source, tests, documentation, configuration, generated files, and
orchestration configuration.

### Delivery mode

A mutation request is investigated read-only before activation. The plan gate simultaneously
approves the plan and enters Delivery.

Delivery is task-scoped. Orch returns automatically to Assist when all associated PRs are merged
or abandoned.

## 8. Human gates

The normal workflow has two required human gates. Before autonomy grants (#353) a person had to
pass both on every run; now an active autonomy grant may pass either gate for the user on a
Claude Code run (see "Autonomy grant exception" below). A gate a grant cannot pass still needs
a person, and a human approval works exactly as before.

### Plan and activation gate

The plan gate shows, for every proposed issue:

- Objective and acceptance criteria.
- Executor role.
- Exact executor model and execution profile.
- Routing rationale.
- Exact reviewer model and execution profile.
- Dependencies and dispatch wave.
- Required tests.
- Risk classification.
- Relative usage class.

Before #534, Delivery approval bound the effective execution contract but not
its checkout or GitHub destination. After #534, the gate also shows and binds the
canonical primary checkout and GitHub host/owner/repository plus its repository
ID. Every activation entry point, including activation under a Claude grant,
rechecks those identities before effects. Orch refuses missing, malformed or
different target evidence; obtain a fresh gate and approval. Before the #534
write-binding fix, activation pinned its GitHub commands to the checked
host/owner/repository selector, which could be reassigned after the check.
After the fix, activation addresses its GitHub reads and writes to the checked
node ID on the verified host, with no name fallback. OpenCode's MCP gate,
activation and dispatch additionally require independent host evidence that the
invoking session is at that primary checkout.

Native choices:

- Approve and enter Delivery.
- Adjust agent routing.
- Revise scope.
- Cancel and remain read-only.

Even a one-line tracked-file change receives a compact one-issue plan.

Before autonomy grants (#353) only a person's approval activated a plan. Now an approval given
under an active autonomy grant (`grant-approve-and-enter-delivery`, approver `grant:<id>`) also
activates one, but only when the grant covers the plan gate, its run budget has room, the plan's
host is `claude`, no issue declares a risk domain, and the calling Claude Code session is the
grant's current session holder. Any other case is refused, naming the stop, before activation
changes anything. The run records `grant:<id>` as its plan approver, and every issue's audit
record says no person reviewed or approved the plan.

### Merge gate

Every PR requires explicit human merge confirmation. Plan approval, review approval, or prior
merge approval never authorizes another merge.

Before autonomy grants (#353) that confirmation always came from a person. Now, for an issue in
a run the same grant activated, an approval given under that grant (`grant-approve-merge`,
approver `grant:<id>`) may confirm the merge instead. It is refused, and the issue stays
awaiting merge, when the grant has expired, been revoked, used its merge budget or does not
cover the merge gate; when the calling session is not the grant's current holder; when the
issue's history holds any escalation, block or block resolution; when its reviewer was the
downgraded reviewer; when required CI is anything but passing, including no required checks; or
when the PR changes a protected path. It is still one approval for one PR at one head.

Before named review risks, those were the grant's merge stops. Now an
otherwise approving reviewer can name one residual risk requiring human
acceptance. The merge report presents the risk, its trigger, impact and
recovery with the PR, full reviewed head, and required CI. One answer at the
existing merge gate must explicitly accept that risk and approve that merge.
No grant or manual CI path substitutes for it. No-risk reviews and ordinary
advisories keep the existing gate. See [named review risk acceptance](docs/named-review-risk.md).

Before #397 the protected paths were one list compiled into the binary for Orch's own source, the
same in every repository, and a grant needed nothing from the repository's configuration. Now
they are a built-in floor every repository gets (instruction files including `AGENTS.override.md`,
git attributes, host agent harness configuration in `.claude`, `.codex`, `.opencode`,
`.agents/skills`, `.mcp.json`, `opencode.json` and `opencode.jsonc`, and a fixed set of dependency
manifests, lockfiles, registry settings and install, build or release scripts, all at any depth,
and the root `.github/workflows`,
`.github/actions`, `LICENSE` and `.orchestrator`) plus the paths in the `[protected]` section of
the repository's committed `.orchestrator/config.toml`. Before #412 the floor did not cover the
host harness configuration, `.github/actions` or manifests such as `Gemfile`, `pom.xml` and
`go.work`, and this paragraph said it covered every common dependency manifest. A grant merge is also refused, and
`orch grant preview` and `orch grant create` refuse, when that section is missing or records a
survey methodology version other than the binary's.

Before #418 the floor omitted `.agents/skills` and `AGENTS.override.md`; now it covers both at
any depth. `.agents/skills` covers itself and its descendants, not `.agents` itself or its other
subdirectories. File-name matching, directory-path matching and the existing Windows alias
normalization apply to these additions just as they do to the other floor entries.

Exceptional blockers may require clarification. Material changes to scope, architecture, issue
decomposition, or routing return to the plan gate.

### Autonomy grant exception

In a run a grant activated, the non-approving review that takes an issue past the grant's
fix-cycle limit (the third under the default limit of 2) blocks the issue as a human decision
that only `orch run resolve-block` clears. Every grant approval is recorded against the grant
with its run (and, for a merge, its issue, PR and head commit) and never exceeds the grant's
run or merge limit. A grant is not a security boundary against a misbehaving model: like a
human approval, a grant approval is an assertion, and its stops guard against accidents and
drift.

## 9. Roles

### Architect

Owns:

- Requirements discovery.
- Architecture and design.
- Issue decomposition.
- Routing and escalation.
- Plan-gate presentation.
- Final review judgment.
- Human communication.
- Memhub write workflows.

The Architect never edits tracked repository files.

### Scout

Owns read-only work:

- File and symbol discovery.
- Code-path tracing.
- Documentation lookup.
- Evidence collection.
- Concise summaries for the Architect.

### Implementer

Executes narrow, approved, normally difficult changes. It follows the approved architecture and
works only in its assigned worktree.

### Specialist

Executes approved changes where implementation itself remains unusually difficult:

- Ambiguous cross-system debugging.
- Concurrency and synchronization.
- Authentication and authorization.
- Sensitive data handling.
- Database migrations and rollback.
- Performance and algorithmic work.
- Cross-cutting refactors with hidden invariants.
- Runtime or platform-specific behavior.

A Specialist does not silently redesign the approved contract.

### Reviewer

Independently verifies:

- Acceptance criteria.
- Scope discipline.
- Correctness and regression risk.
- Test evidence.
- CI state.
- Security and data-safety concerns.
- PR-manifest accuracy.

Review is a distinct role, not an implementation tier.

## 10. Default model profiles

All entries use exact model versions.

### Codex

| Role | Model | Effort |
|---|---|---|
| Architect | `gpt-6-astra` | `xhigh` |
| Scout | `gpt-5.6-luna` | `max` |
| Implementer | `gpt-6.1-sol` | `xhigh` |
| Specialist | `gpt-6.1-sol` | `max` |
| Reviewer | `gpt-6-astra` | `medium` |
| Safe review downgrade | `gpt-6.1-sol` | `high` |

### OpenCode V2

| Role | Provider/model | Variant |
|---|---|---|
| Architect | `openai/gpt-5.6-sol` | `xhigh` |
| Scout | `openai/gpt-5.6-luna` | `max` |
| Implementer | `openai/gpt-5.6-terra` | `max` |
| Specialist | `openai/gpt-5.6-sol` | `max` |
| Reviewer | `openai/gpt-5.6-sol` | `xhigh` |
| Safe review downgrade | `openai/gpt-5.6-sol` | `high` |

Before optional OpenCode variants, these values were stored in each role's
`effort` key and every generated model reference appended `#effort`. After the
change, OpenCode stores a model-specific optional `variant`; an omitted
committed variant or explicit empty local override generates the bare
provider/model. Schema-v1 `effort` remains a load-compatible
alias with the same effective selection and revision meaning. This change is
restricted to OpenCode roles: every Claude Code and Codex role retains its
required `model` plus `effort` shape and its existing rendering and routing.

On the minimum `opencode2 v0.0.0-beta-18314` contract, and on newer numeric beta
builds that preserve it, initialization, configuration, and local configuration
derive each OpenCode role's choices from the repository's live,
returned-location-validated catalog. Every role may select a different enabled,
tool-capable text `provider/model`; only that model's advertised variants are
offered, and a model with none uses the bare reference.
Catalog model and variant domains are emitted as deterministic native pages of
two or three mutually exclusive choices with explicit previous/next navigation,
each answer appearing exactly once; a one-answer domain adds cancel. Discovery
failure or an empty agent-capable catalog blocks initialization and OpenCode role
edits while unrelated configuration edits preserve existing role values.
Activation re-discovers the catalog and fails before mutation if any of the six
configured provider, model, or variant selections is unavailable.

The OpenCode session-context hook compares the selected model only for a root
main session against `hosts.opencode.roles.architect`, including its optional
variant. It reports a mismatch in context but never changes the session model;
child sessions are not compared to the Architect selection.

#### Optional DeepSeek-led mixed-provider setup preset

With a supported OpenCode V2 runtime (`opencode2` or `opencode`) detected and
enabled, init offers an explicitly opt-in alternative to the shipped defaults
above. Configure and configure-local offer the same preset when editing
OpenCode roles. Merely detecting or enabling OpenCode never selects it.

| Role | Provider/model | Variant |
|---|---|---|
| Architect | `opencode-go/deepseek-v4.1-flash` | `max` |
| Scout | `opencode-go/glm-5.3-flash` | `high` |
| Implementer | `openai/gpt-6.1-sol` | `high` |
| Specialist | `openai/gpt-6.1-sol` | `xhigh` |
| Reviewer | `openai/gpt-6.1-sol` | `xhigh` |
| Safe review downgrade | `opencode-go/deepseek-v4.1-flash` | `max` |

Every exact provider/model and variant must be present in the current project
catalog before the preset can be selected, proposed, or applied. Each step,
including summary and application, revalidates completeness even if a role was
customized. Missing models, variants, or catalog data produce actionable
explanations, never substitute models. A nonempty but incomplete catalog still
permits ordinary manual role customization.

The preset seeds the existing per-role questions, not a runtime mode or general
preset framework. Users may customize every selection before the existing final
approval. Declining preserves the manual/default path, committed selections,
and effective local preferences as appropriate. Output uses separate `model`
and `variant`, with no legacy `effort` for preset-selected roles. Unrelated hosts
and settings remain unchanged, as do shipped defaults and this repository's
Codex-matching shared role selections unless explicitly edited and approved.
There is no binary installation, global host configuration change, or automatic
session switch. Users must manually select the main-session Architect model and
variant in OpenCode: `opencode-go/deepseek-v4.1-flash` with `max` when accepting
the preset defaults.

### Claude Code

| Role | Model | Effort |
|---|---|---|
| Architect | `claude-opus-5-5` | `xhigh` |
| Scout | `claude-sonnet-5-5` | `medium` |
| Implementer | `claude-sonnet-5-5` | `high` |
| Specialist | `claude-opus-5-5` | `high` |
| Reviewer | `claude-opus-5-5` | `high` |
| Safe review downgrade | `claude-sonnet-5-5` | `high` |

While available through subscription, a local ignored override may select:

```toml
architect.model = "claude-fable-5"
architect.effort = "xhigh"
```

If Fable 5 becomes durably available, changing the committed default requires a normal Delivery
PR.

## 11. Routing and escalation

- Scout uncertainty escalates to the Specialist model in read-only mode.
- An Implementer encountering unusually hard execution transfers the worktree to a fresh
  Specialist.
- Unresolved architectural ambiguity returns to the Architect.
- One meaningful weak-model failure triggers escalation; Orch does not repeatedly retry an
  underpowered model.
- A downgraded reviewer reporting uncertainty triggers a complete strong-model review.
- Security, authentication, authorization, secrets, cryptography, migrations, concurrency, data
  integrity, and destructive operations route directly to Specialist plus strong Reviewer.
- Uncertainty favors the stronger route.

Reviewer downgrade is permitted only when a change is affirmatively mechanical, low-risk, fully
specified, and unsurprising.

## 12. Delivery workflow

1. Receive a mutation request in Assist.
2. Read memhub context when required.
3. Investigate using read-only Scouts.
4. Prepare the Delivery plan.
5. Present the native plan gate.
6. On approval, create GitHub issues.
7. Create one feature branch/worktree per issue.
8. Dispatch one executor per issue.
9. Commit, push, open one PR, and record verification evidence.
10. Run independent review.
11. Consolidate all review findings into one response per fix cycle.
12. Escalate or resume as required.
13. Wait for required CI.
14. Present a ready-to-merge report.
15. Wait for explicit human approval. Before autonomy grants (#353) always a person's; now an
    active autonomy grant may give it for the user, past its stops (§8).
16. Merge using the configured strategy.
17. Confirm issue closure and record the merge result.
18. Delete the merged remote branch.
19. Remove and prune the worktree.
20. Fast-forward the primary checkout.
21. Run memhub wrap-up when appropriate.
22. Return to Assist.

One issue maps to one branch/worktree and one PR.

Before #517, step 13 had no explicit manual CI continuation, and a reviewed PR
already merged without Orch's gate could not finish normally. The ordinary
workflow remains the default. A fresh attributable human CI exception can now
accept observed incomplete checks for one independently reviewed head, followed
by separate merge approval. A distinct acknowledgment can reconcile that same
reviewed head only after it is proven merged, without fabricating prior approval.
Both retain actual CI and use separate cleanup/completion; neither waives probes,
review, decisions, grants, hooks or GitHub protection. See
[manual request contracts and blast radius](docs/manual-ci-exceptions.md).

Before named risks, these manual paths applied to any otherwise eligible
review. Now they apply only to no-risk reviews. For a named risk, steps 14–15
carry the risk and obtain one explicit acceptance and merge confirmation. The
engine records that exact decision before step 16; observing GitHub has already
merged cannot supply a missing decision. Steps 16–22 retain the normal merge,
closure, cleanup and completion flow.

Before, the named-risk decision was recorded on the issue and the open PR.
Now its receipt stays on the issue linked from the PR. The engine confirms
the pinned PR is still open and unchanged, then saves the receipt's local
checkpoint before submission. A receipt without the checkpoint is audit
history, not permission or proof of merge.

Before the direct-only check, step 16 used `gh pr merge` for both paths and
could defer on GitHub's queue. Now named risks require a direct expected-head
merge and refuse a required queue or existing deferred operation. No-risk
submissions retain their command. Both still require the post-command live
confirmation of `MERGED` at the expected head before step 17.

## 13. GitHub model

### Labels

Every issue carries:

- One status: `ready`, `in-progress`, `blocked`, `needs-human`, `awaiting-review`, or `delivered` (terminal; set by merge just before the issue closes).
- One type: `feature`, `bug`, `chore`, `infra`, `docs`, or `research`.
- One role: `implementer` or `specialist`.
- One risk: `standard` or `critical`.
- Optional repository-defined area labels.

### Audit record

Every issue and PR records:

- Selected role.
- Exact executor model and execution profile.
- Routing rationale.
- Exact reviewer model and execution profile.
- Escalations or substitutions.
- Configuration revision.
- Named verification commands and results.

Models do not become GitHub labels.

## 14. Concurrency

- One active Delivery coordinator per repository across all hosts.
- The active run may contain multiple issues.
- Default maximum: three concurrent subagents.
- Initialization may configure another cap.
- Potentially conflicting writes serialize.
- Every mutating Delivery command invocation holds that serialization through its final persisted
  state and metrics update; process exit releases it automatically.
- Read-only plan and status commands do not acquire mutation serialization.
- Read-only Scouts may run concurrently within the cap.
- Review begins only after the reviewed PR stops changing.
- Unaffected issues continue while another issue is blocked.
- A second host may inspect status but cannot mutate or dispatch.

## 15. Enforcement and recovery

Orch fails closed.

- Assist denies tracked-file mutation.
- The guard enforces containment and cannot attribute a write to a role or a specific executor.
- Writes must remain inside the registered worktree.
- The active branch must not be `main`.
- Completion requires a commit, pushed branch, PR, targeted-test evidence, and explicit CI state.
- The guard does not attribute writes to roles. Claude Code's Scout has no shell tool, but its
  Reviewer and safe review downgrade do, so their read-only discipline for shell-mediated writes
  rests on instructions. Codex has no per-agent tool whitelist. The OpenCode `orch.delivery`
  guard is host-global and cannot attribute a write to a dispatched role. Its native
  `orch-scout`, `orch-reviewer`, and `orch-reviewer-safe` definitions mechanically deny `edit`,
  `shell`, and `subagent`; the `edit` denial covers every built-in V2 mutation tool. OpenCode's
  read-only role enforcement therefore comes from those definitions, not the guard.
- For Claude Code and Codex reviewers, the pre-write hook covers only file-write tools, so their
  read-only discipline for shell-mediated writes rests on instructions plus host approval prompts.
  OpenCode's native scout and reviewer definitions mechanically deny `shell`, so that gap does not
  apply to OpenCode.
- No agent may merge.
- Hook, authentication, GitHub, or validation failures produce a blocked run.
- Blocked worktrees and branches are preserved.
- `orch abort` stops dispatch and returns to Assist without deleting work.
- Cleanup or abandonment deletion requires explicit confirmation.
- No bypass command exists.

## 16. CI, dependencies, and merge policy

- Squash merge is the default repository strategy.
- Initialization may select squash, rebase, or merge-commit.
- Required CI must be green.
- If no CI exists, the plan gate states that explicitly.
- A failure is pre-existing only when reproduced on the base branch.
- New dependencies require human approval.
- Material dependency-driven scope changes return to the plan gate.
- Finding a secret stops the entire Delivery run.
- Cleanup failures keep the run incomplete.

The green-CI rule remains the default. Before #517 it had no manual exception;
after #517 only the explicit human requests described in §12 and
`docs/manual-ci-exceptions.md` can accept observed incomplete CI for one reviewed
head. A grant or failed probe still cannot satisfy it.

## 17. Configuration

Committed canonical configuration:

```text
.orchestrator/config.toml
```

Ignored machine-local overrides:

```text
.orchestrator/config.local.toml
```

Requirements:

- Exact model versions.
- Per-host independent profiles.
- Configuration revision identifier.
- Schema version.
- Concurrency and merge settings.
- Memhub mode.
- Metrics setting.
- No secrets.
- Local overrides never weaken mandatory workflow policy.

Canonical configuration changes use Delivery. Local override changes use native confirmation but
do not require a tracked PR.

## 18. Initialization

Global host plugins are installed before repository initialization.

`orch init`:

1. Detects installed hosts.
2. Detects Git, GitHub, and memhub.
3. Explains Assist and Delivery.
4. Explains every role.
5. Collects exact model and host-native execution-profile choices through native dialogs.
6. Collects concurrency, merge, memhub, and metrics settings.
7. Shows the resulting configuration.
8. Shows proposed `AGENTS.md` and `CLAUDE.md` changes.
9. Presents final approval.
10. Creates a bootstrap issue.
11. Dispatches a bundled bootstrap executor.
12. Writes configuration in an isolated worktree.
13. Validates the installation.
14. Opens and reviews a bootstrap PR.
15. Waits for human merge approval.

Claude Code, Codex CLI, and OpenCode V2 may be enabled independently. Adding another host later uses Delivery.

## 19. Managed instruction blocks

Orch creates or updates root `AGENTS.md` and `CLAUDE.md` as applicable.

```md
<!-- orchestrator:managed:start version=1 -->
...
<!-- orchestrator:managed:end -->
```

Rules:

- Show exact diffs before approval.
- Preserve user-authored content and formatting.
- Never modify global instruction files.
- Stop on conflicting instructions.
- Report nested-file conflicts without silently editing them.
- Detect stale managed-block versions.
- Upgrade blocks only through Delivery.
- Remove only the managed block during deinitialization.
- Delete an entire tool-created file only when empty otherwise and explicitly approved.

The block stays concise and points to the canonical configuration and plugin workflow.

## 20. Memhub integration

Memhub is an optional product adapter but required in the intended target repository.

When required:

- Delivery planning blocks if memhub health or recall fails.
- The Architect reads rendered `PROJECT.md` once at session start.
- The Architect performs relevant recall before planning.
- Scouts and executors may perform read-only recall.
- Memhub commands execute with the main checkout as an explicit process working directory.
- Worktrees never receive copied databases.
- Subagents never write, render, reindex, sync, or accept memhub state.
- Only the Architect initiates memory writes.
- Memhub's approval gates remain intact.
- Wrap-up occurs after merges and durable decisions.
- GitHub remains operational state; memhub remains durable knowledge.
- Orch creates no competing rolling-memory ledger.
- Reindexing always requires human approval.

Initialization supports `required`, `best-effort`, and `off`. The intended repository selects
`required`.

## 21. Metrics and evaluation

Metrics are off by default.

When explicitly enabled, local gitignored storage may record:

- Role, model, and host-native execution profile.
- Routing rationale.
- Available token and cache counts.
- Duration.
- Success, block, retry, and escalation.
- First-pass review outcome.
- Reviewer model and verdict.
- CI state.
- Model fallback.

No data is transmitted externally.

Future evaluation may compare two configurations on the same read-only Scout or Reviewer task.
Write-producing A/B evaluation is out of scope for v1.

## 22. Command surface

Logical commands are consistent across adapters:

```text
orch init
orch status
orch doctor
orch configure
orch configure-local
orch resume
orch abort
orch metrics
orch render-agents
```

There is no manual Delivery command. Plan approval activates Delivery, and completion returns to
Assist.

`orch render-agents` generates all five dispatched role definitions for every enabled host from
the effective `hosts.<host>.roles` configuration. It writes Claude Markdown under
`.claude/agents/`, Codex TOML under `.codex/agents/`, and OpenCode Markdown under
`.opencode/agents/`, using each shipped plugin definition as
the canonical body and changing only routing fields the host supports. OpenCode writes
`provider/model#variant` when selected and bare `provider/model` otherwise. All destinations are
gitignored machine-local output. Doctor checks every enabled host and activation checks the
selected host; missing, unreadable, or stale definitions fail closed with the affected paths and
the render command as remediation. Installed-adapter health is checked separately.

## 23. Acceptance criteria

V1 is acceptable when:

- All three hosts can initialize independently using native question dialogs.
- Initialization creates a reviewed bootstrap PR without editing the primary checkout.
- Assist reliably blocks tracked-file changes.
- Delivery cannot write outside registered worktrees.
- Every mutation receives an approved issue and PR.
- Exact model and host-native execution-profile selections appear in issues and PRs.
- Routing and conservative escalation behave as configured.
- Only one cross-host Delivery run may own a repository.
- Interrupted runs resume without losing branches or worktrees.
- No merge occurs without explicit human approval. Before autonomy grants (#353) that approval
  was always a person's; now it may come from an autonomy grant the person created, past the
  grant's stops (§8), recorded as the grant's.
- CI and targeted verification are reported honestly.
- Managed instruction blocks preserve existing content.
- Required memhub failure blocks Delivery planning.
- Disabled metrics create no metrics storage.
- Successful merge leaves the primary checkout current and no stale worktree behind.
- Behavior is validated on Windows, macOS, and Linux.
- Codex and Claude adapters retain their shared parity tests; OpenCode passes its native adapter tests and exact beta-18314 smoke check.

## 24. Deferred implementation decisions

The implementation plan must later choose:

- Shared-core language and runtime.
- Packaging and update mechanism.
- Cross-platform process and locking primitives.
- Host minimum versions.
- Native question-tool compatibility handling.
- State-storage format.
- Test harness and fixture repositories.
- Whether Fable 5 becomes the committed Architect default.
- When to evaluate lower Implementer effort and Scout alternatives.
