---
name: orch-delivery
description: >-
  Drives an Orch Delivery run from OpenCode V2: plan construction, the
  plan gate, activation, and the per-issue dispatch/review/merge loop.
  Load this after orch-architect, once a mutating request has been
  read-only investigated and a plan is ready to propose. References the
  `orch` binary's `orch run <verb>` engine for every decision; never
  reimplements its policy.
---

# Orch Delivery

This skill is the wire contract and presentation layer for a Delivery
run. Every decision (what routes where, what is allowed next, what a
gate result means) comes from `orch run <verb>`; your job is to
construct honest requests, run the verb, and present its result
faithfully.

## The CLI JSON pattern

Use this pattern for CLI calls selected by the workflow below. Dispatch transport
selection and recovery in per-issue step 1 take precedence over this CLI pattern.

1. Write the request JSON to a scratch file in the OS temp directory,
   **outside the repository** (never inside the working tree or a
   worktree).
2. Pipe the scratch file to `orch run <verb>` and capture stdout.
   PowerShell (5.1 and pwsh 7) rejects `<` ("The '<' operator is
   reserved for future use."); use the pipe form instead:
   `Get-Content -Raw <scratch-file> | orch run <verb>`. On Windows
   PowerShell 5.1 specifically, that pipe alone silently corrupts
   non-ASCII (em dashes, `§`) into `?`; guard it with
   `$OutputEncoding = New-Object System.Text.UTF8Encoding $false;
   Get-Content -Raw -Encoding UTF8 <scratch-file> | orch run <verb>`.
3. Exit 0: parse stdout as the verb's JSON result.
4. Non-zero exit: the engine refused. Present the stderr message
   **verbatim** — never paraphrase, never retry blind, never work
   around it. Any later request needs different facts, different approval or a
   resolved precondition, and must follow that verb's recovery rules.

`orch run status --json` never reads stdin — call it bare.

Selection-bearing wire versions are closed: StatusDoc `4`, GateDoc `4`, Dispatch `4`, Escalate `2`, Review `4`.
Reject any other `schema_version` before reading or submitting a `Selection`.

## PlanDoc construction

Build a `PlanDoc` (`schema_version: 1`) honestly. Routing is derived
entirely from the facts you declare; there is no field to choose a
model or execution profile yourself. "Adjust agent routing" at the gate always
means: revise the facts that were wrong and resubmit — never hand-edit
a routed selection.

```json
{
  "schema_version": 1, "host": "opencode", "title": "...", "summary": "...",
  "issues": [{
    "id": "issue-slug", "title": "...", "objective": "...",
    "acceptance_criteria": ["..."], "type": "feature",
    "area_labels": ["..."],
    "facts": {
      "read_only": false, "unusually_difficult": false,
      "risk_domains": [],
      "downgrade": {"mechanical": false, "low_risk": false,
                     "fully_specified": false, "unsurprising": false}
    },
    "depends_on": [], "wave": 1, "required_tests": ["..."],
    "tests_ci_does_not_run": ["..."],
    "fixes": [123],
    "usage_class": "medium"
  }]
}
```

`facts.read_only` must be `false` for every issue — read-only work
belongs in Assist. `depends_on` names issues by `id`; a dependency's
`wave` must be strictly less than the depending issue's. `usage_class`
is `light`, `medium`, or `heavy`. `area_labels` are repository-defined:
every one you declare must already exist in the repo — activation fails
closed at a read-only preflight if any is missing (create it with
`gh label create <name>` or drop it from the plan).

Write `acceptance_criteria` and `required_tests` as a floor, not a
survey. Each acceptance criterion names one behavior that must hold once
the issue is done — a specific, checkable outcome an executor can
satisfy and a reviewer can confirm without guessing — never an
open-ended instruction like "handle edge cases" or "add tests" that
leaves the bar for "done" to be invented later. Each required test names
the exact command that gates the change (`go test ./...`, `gofmt -l .`);
it is not an invitation for comprehensive coverage, just the check this
change must pass.

Before adding plan scope or treating a risk as a blocker, name its concrete
trigger, who or what is affected, plausible impact and recoverability. Weigh
credibility and consequences together: possibility alone is not a blocker,
and a credible rare path to serious loss can justify stopping.

When the repository's CI does not run one of those required tests — it
sits behind a build tag no workflow enables, needs a tool or credential
CI has not got, or no workflow invokes it at all — name that exact
command in `tests_ci_does_not_run`. Every entry must match one of the
same issue's `required_tests` strings exactly, or the plan is rejected.
The engine renders the declaration beside the test it names at the plan
gate, in the created issue body, and in the dispatch result, so the human
approves knowing which of the issue's gates CI actually holds and the
executor knows which check nothing but a local run will ever execute.
Omit the field unless you checked the repository's workflows yourself: it
is a claim about that repository, and saying nothing is honest where a
guess is not. Omitting it never asserts that CI runs everything.

When an issue fixes a defect that an earlier merged pull request of this
repository shipped, list that PR's number in `fixes`, so `orch metrics
report` can attribute the escaped defect to the issue that merged it. The
field is optional; leave it out when the issue fixes no merged PR's defect,
and a plan that lists none is digest-identical to one written before the
field existed. `orch run plan` refuses a plan whose `fixes` holds a number
that is not positive or holds the same number twice. `orch run activate`
checks each listed PR before creating any issue, branch or worktree and
refuses, naming the PR, if it does not exist in the repository or is not
merged. The gate and the created issue body list the PRs an issue fixes,
and the issue's activate metrics event records them; nothing else carries
them. A fixed PR that no recorded merge event names (one merged before
merge events recorded PR numbers) is reported as unattributed rather than
guessed.

An acceptance criterion describes an observable outcome, and never
names a function, a control-flow step, or a validity notion the change
is expected to introduce. Naming one that does not exist yet hands the
executor a design to invent in order to satisfy the wording, and every
later review then grades how completely that invention was built rather
than whether it needed to exist at all — state what must be true once
the issue is done, and leave the mechanism to the executor.

A criterion requiring evidence the repository cannot produce is not a
valid criterion. When nothing in the repository can observe what the
criterion asks about — how an agent routes, what it decides, whether it
follows an instruction it was given — the only thing that could satisfy
it is a check on a proxy, such as a test asserting the instruction's
prose is still present, which pins the words and says nothing about the
behavior. Ask what evidence would settle the criterion before you write
it: if the honest answer is a proxy, write the criterion against
something the repository can actually produce evidence for, or leave it
out of the plan.

The engine appends one acceptance criterion to an issue with any
`facts.risk_domains`, and none otherwise. The `GateDoc`, created issue body,
audit record, and `DispatchResult.acceptance_criteria` carry it last. Present
it with the other criteria at the plan gate; do not duplicate it in `PlanDoc`.

Before contract 6, it required an inventory of every touched element and
whether its prior behavior held, in-place before-and-after for removed behavior,
and checking whether a named restriction applied to one symbol or every symbol
of its kind.
For new plans it reads:

Blast radius (contributed by Orch because this issue declares a risk domain,
not by the plan document): identify in the pull request body material changes
to behavior users, operators or other callers rely on, including affected
safety boundaries and recovery. Missing internal names, fixture entries or
immaterial wording alone do not fail this criterion.

Passing tests alone do not settle this criterion.

Plan text must never reference machine-local or gitignored paths such
as `.memhub/`, `.orchestrator/state.json`, or
`.orchestrator/config.local.toml` — an executor sees only the committed
tree inside its worktree, and none of these exist there.

Before submitting a `PlanDoc`, verify every fact an acceptance
criterion asserts about the repository — a path, a file, a symbol,
or a count — by running the command that checks it: `git ls-files`,
`git check-ignore`, or a grep whose output you actually read. A
count you have not confirmed this way belongs in the criterion as
"every site" — a form an off-by-one cannot falsify — not a specific
number like "the five sites". Read one issue's acceptance criteria
together as a set, not one at a time, and confirm that a single
implementation can satisfy all of them simultaneously. Symbol
visibility across a package boundary is a concrete way a set
becomes contradictory: a pair of requirements — one criterion
needing a symbol unexported, another criterion needing a different
package to reach it — is unsatisfiable by construction, so prefer a
criterion stating the invariant actually wanted ("normalization
logic has exactly one source in the module") over one prescribing
the mechanism you imagine delivering it ("a single unexported
function"); the invariant stays satisfiable however the executor
structures the code. When a criterion is justified by a claim that
something currently fails silently or passes while broken, run
that failing case once yourself — in a scratch directory or
throwaway clone outside the repository, never in this checkout
where tracked-file changes are mechanically denied in Assist, the
same convention this file already states for verb request JSON —
and read its actual outcome before writing the criterion — a
mechanism that looks fragile can fail loudly on exactly the change
you feared it would miss — and treat a memhub note or a prior
finding you are relying on as a lead to verify, not evidence to
inherit.

## Plan gate

Call `orch run plan` with the `PlanDoc` on stdin. The result is a
`GateDoc` (`schema_version: 4`): `plan_digest`, `plan_title`, `host`, `target`
(`{checkout, checkout_id, github: {host, owner, repository, id}}`),
`config_revision`, `config_overrides`, `merge_strategy`, `execution`, `memhub`
(`{mode, probe, recall, detail}`), `ci` (`{workflows_present, statement}`), and
`issues[]` — each with `id`, `title`, `objective`,
`acceptance_criteria`, `role`, `executor` and `reviewer` (each either
`{model, variant}` or `{model, no_variant: true}`), `reviewer_downgraded`,
`routing_rationale`, `depends_on`, `wave`, `required_tests`,
`tests_ci_does_not_run`, `fixes` (present only when the plan lists some), `risk`,
`usage_class`, `labels`.

Render the gate in full prose before asking anything: every field of
every issue (name the exact provider/model#variant or bare provider/model
plainly, and explain a
`reviewer_downgraded` via `routing_rationale`), then the run-level
fields (`plan_title`, `host`, `merge_strategy`, `config_revision` +
`config_overrides` if any, `memhub`, `ci`).

Display `target.checkout` and the full `target.github` host/owner/repository
and `target.github.id` before asking. Refuse an unsupported gate or a missing
or mismatched target, including a missing repository ID.
The optional OpenCode MCP plan gate, activation and dispatch also verify the
invoking session is at the launch-bound Git primary; do not treat a report
from a pinned server as session evidence or route around a workspace refusal.
Use [project-scoped registration](../../../../docs/mcp-status.md#opencode-project-registration).

Render each entry of `tests_ci_does_not_run` against the required test it
names, not as a list of its own: the human is approving that command as a
check nothing but a local run will ever execute. An absent field is the
plan saying nothing about CI coverage — never report it as a finding that
CI runs every required test. Render `fixes`, when present, as the merged PRs
the issue fixes; an issue without it fixes none that the plan named.

Then ask, via OpenCode's `question` tool, **one** question — header `Plan
gate` — offering exactly these four options in order (one question, nothing to
batch):

- `Approve and enter Delivery`
- `Adjust agent routing`
- `Revise scope`
- `Cancel and remain read-only`

"Adjust agent routing" = revise the facts that drove the unwanted
routing and resubmit to `orch run plan` for a fresh gate; routing is
always re-derived, never edited directly. "Revise scope" = change what
the plan covers (issues, objectives, acceptance criteria) and resubmit
the same way. "Cancel and remain read-only" = no activation; return to
Assist conduct.

## Activation

On approval, call `orch run activate` with an `ActivationRequest`
(`schema_version: 3`) carrying the **identical** `PlanDoc` just gated
(same decoded content — the digest is recomputed server-side) plus:

```json
{
  "schema_version": 3,
  "plan": { "...": "the exact gated PlanDoc" },
  "approval": {
    "plan_digest": "sha256:...", "approved_by": "...",
    "target": {
      "checkout": "/absolute/path/to/primary", "checkout_id": "sha256:...",
      "github": {"host": "github.com", "owner": "owner", "repository": "repo", "id": "R_kgDOAAAAAQ"}
    },
    "approved_at": "2026-07-12T00:00:00Z",
    "statement": "approve-and-enter-delivery"
  }
}
```

Copy `GateDoc.plan_digest` and the exact `GateDoc.target` into `approval`.
Before GateDoc v3, the digest bound only the submitted plan; v3 bound the
effective contract (submitted scope, engine-contributed criteria, routing and
`execution` settings), not the checkout or GitHub destination. GateDoc v4
binds that same contract plus the verified target, including the repository ID
that distinguishes repositories at the same name. Present `execution` (all
six profiles, concurrency limit, merge strategy, memhub mode, and metrics
setting) alongside the issues. Never compute approval from `PlanDoc.Digest`
or reuse an old approval. The earlier byte-for-byte instruction is relaxed:
JSON whitespace and object-key order do not change approval. Activation v1/v2,
missing or malformed identity, and target drift are refused; re-gate with
matching engine and adapter versions and obtain fresh approval. Expect
`ActivationResult` schema 3.

Before state v6, v5 recorded the contract version and effective execution digest. State v6 retains them and adds block causes and resolution history; v4/v5 remain inspectable, but lifecycle verbs and resume refuse to hot-migrate them: finish using the original engine, or abort and re-plan. Effective configuration drift, including local overrides without a revision change, also requires restoring the approved settings or aborting and re-planning. This restriction applies to every lifecycle verb and resume; engine-authorized issue escalation within the approved profiles remains supported.
Approval contract v4 bound the checkout and GitHub target; v5 added the
named-risk gate. Approval-contract v6 also refuses older approvals for
lifecycle verbs and resume, even with state v6. Check `GateDoc.execution.version`
is 6 before approval: v6 changes the contributed criterion for new approvals,
not state or wire schemas.
Inspection and explicit abort remain available. Finish an active run with
its original engine and matching adapters, or abort and seek fresh approval.
Keep its approved criteria and recorded reviews as written.

`approved_by` = `git config
user.name`, falling back to `"human"`. `approved_at` = current time as
UTC RFC3339. `statement` is the exact literal
`approve-and-enter-delivery`.

The result (`ActivationResult`) carries `run_id` and, per issue,
`id`/`number`/`url`/`branch`/`worktree`. The run is now in Delivery.

## Per-issue loop

Work issues in wave order, never more than `concurrency.max_subagents`
in flight at once. OpenCode does not expose exact child-session usage as an
engine value. Omit all optional usage fields; never estimate or substitute
parent-session usage.

1. **Dispatch** — At the verified primary checkout, confirm the approved active
   run, target issue's `worktree-ready` phase and normal engine prerequisites
   from fresh read-only state. Discover `orch_run_dispatch` in the native tool
   catalog before any dispatch attempt. When available, call it once with
   `{"schema_version": 4, "issue_number": N}`. Result
   (`DispatchResult`): `branch`, `worktree`, `executor`, `reviewer`,
   `rationale`, `objective`, `acceptance_criteria`, `required_tests`,
   `tests_ci_does_not_run`. Reject a missing, malformed or non-schema-4 brief
   before reading its routed selections or launching a child.

   Use `orch run dispatch` only after confirmed tool absence before any dispatch
   attempt, under the same verified preconditions, with the same schema-4 request
   via the CLI JSON pattern above. Discovery errors, binding failures and policy
   refusals are not tool absence: stop and report them, never route around them.

   After any dispatch error, cancellation or uncertain result, inspect fresh
   read-only status, issue context and actual Git/GitHub artifacts, then follow
   normal authorized engine recovery (`resume`/`abort` or its stated fresh-plan/
   repair path). Failure is not a rollback guarantee. Do not automatically retry,
   switch transports or launch a child from an unverified brief, even if the
   phase appears unchanged. Read-only observations are not dispatch receipts.

2. **Dispatch the executor** — Only after a successful, verified schema-4 brief,
   separately launch `orch-implementer` or
   `orch-specialist` (per the routed role) through OpenCode's `subagent` tool.
   The agent that actually runs is whatever its project definition under
   `.opencode/agents/` pins with `model: provider/model#variant` or bare
   `model: provider/model`. Before
   dispatching, the selection **currently in force** for the routed role —
   `DispatchResult`'s `{model, variant}` or `{model, no_variant: true}`,
   superseded by the most recent `EscalateResult` selection if the issue has been rerouted since
   dispatch, never the dispatch-time value once superseded — **must match a
   project `orch-*` agent definition exactly**. The project definitions are the
   authority for what that match requires, not this list: by default they pin
   `orch-scout` openai/gpt-5.6-luna#max, `orch-implementer`
   openai/gpt-5.6-terra#max, `orch-specialist` openai/gpt-5.6-sol#max,
   `orch-reviewer` openai/gpt-5.6-sol#xhigh, `orch-reviewer-safe`
   openai/gpt-5.6-sol#high, but a repository that overrides
   `hosts.opencode.roles` and re-renders with `orch render-agents` gets
   different pins. **If no project definition matches the routed selection,
   stop and tell the human — never dispatch a mismatched agent, and never
   report the routed selection as if it ran.** Every dispatch prompt opens
   with:

   ```
   Routed selection: <provider/model#variant or bare provider/model>
   ```

   A selected model-specific variant is pinned as `#variant` in the dispatched
   agent's own project definition and is what actually runs, not layered on
   afterward; a `no_variant: true` selection is pinned as the bare
   provider/model. Before this representation existed, OpenCode reused
   the host-wide `effort` field and always appended it. That legacy config key
   still loads with the same effective variant, but new routed selections never
   call a variant an effort. The host enforces whatever definition was
   dispatched, not that it matches the routed selection — dispatching the
   definition matching the routed selection above is Architect discipline the
   engine does not verify. The opening line is a statement of fact, not a
   behavioral nudge. Transcribe `DispatchResult.objective`,
   `.acceptance_criteria`, and `.required_tests` into the prompt **verbatim** —
   this is the text a human approved at the plan gate, not the Architect's
   recollection of it — along with the worktree path and branch. Transcribe each
   entry of `.tests_ci_does_not_run` against the required test it names, so the
   executor is told which of its required checks CI will not repeat; drop
   nothing, an unstated one reads as a check CI holds.

   Before this increment, the Architect embedded recall and the executor
   never invoked Memhub itself. Now the Architect still performs relevant
   recall with main as cwd and embeds useful history, but every OpenCode Orch
   child role has the four-tool `orch_memhub` exception. Supply expected primary
   memory_root, assigned code_root, Git common directory, branch and observed
   HEAD in each dispatch prompt. Obtain these via read-only
   `orch hook opencode lookup-context --json` from the assigned checkout
   (schema_version `2` with `managed: true`; reject others), not copied memory or guessed ancestor
   paths. Require the child to move its session to that checkout, call native
   bound status first and compare explicit binding filesystem identities with
   the prompt/context before recall, get_row or locate. A mismatch refuses
   lookup and comes back to the Architect, never to main or a broad server/CLI.
   HEAD is revision context, not dirty-code identity: locate's content hashes,
   index and freshness evidence cover tracked code, not an atomic snapshot or
   untracked files. Existing service maintenance may write storage; all
   semantic/admin operations remain Architect-only. Off launches no service;
   best-effort retains mediated fallback and required fails affected
   lookup/preflight. Missing tools/capabilities do not authorize installs,
   configuration repair or full-profile fallback. Shell bypass remains an
   instructional restriction, not a sandbox. Claude/Codex remain mediated;
   OpenCode source/isolated evidence is not installed-live qualification.

3. **PR-open** — once the executor reports verification evidence, call
   `orch run pr-open`:

   ```json
   {"schema_version": 1, "issue_number": N,
    "verifications": [{"name": "...", "command": "...", "result": "...", "detail": "..."}]}
   ```

   At least one verification is required. The verification names
   `required-ci`, `merge`, `abandoned`, and `review-cycle-<n>` are
   engine-owned and are rejected with `ErrBadRequest` before any
   mutation when supplied by a caller. A verification whose text
   describes the branch as a whole — commit counts, file counts, diff
   totals, or scope claims — must be named with the `branch-scope:`
   prefix at this first submission, not on a later cycle: the `name`
   is the identity `orch run review`'s replace-by-name upsert matches
   on, so a prefix added later appends a second entry instead of
   replacing the original, and the unprefixed original persists in the
   audit record permanently. This prefix does not collide with the
   engine-owned names `required-ci`, `merge`, `abandoned`, and
   `review-cycle-<n>`. Result carries `pr_number`, `pr_url`.

4. **Dispatch the reviewer** — once the PR stops changing, dispatch
   `orch-reviewer` **fresh** through OpenCode's `subagent` tool (a new instance,
   not the executor continuing), following the same project-definition match
   rule as the executor above. Base the choice on the reviewer selection
   **currently in force** — `DispatchResult.reviewer`, superseded by the most
   recent `EscalateResult.reviewer` if the issue has been rerouted since
   dispatch, never the dispatch-time value once superseded. If that selection
   names the §10 safe-downgrade profile instead of the standard reviewer
   profile, dispatch `orch-reviewer-safe` by name — it is the project definition
   that encodes that downgrade. **If no project definition matches the routed
   selection, stop and tell the human — never dispatch a mismatched agent, and
   never report the routed selection as if it ran.** `reviewed_head_oid` must be
   the PR's **live** head OID at review time (e.g. via `gh pr view`), never a
   cached value.

   Assign the fresh reviewer a separate registered checkout pinned to that live
   OID, not the executor's concurrently mutable checkout. Supply the same primary
   memory_root but that review code_root, common directory and pinned OID.
   Require moving the review session there and validating native bound status
   before lookup, with the same refusal/fallback rules above. This four-tool
   exception does not widen scout/reviewer edit or shell permissions, weaken
   review independence, change routed-profile matching or bypass any gate.

5. **Review** — the reviewer produces **one consolidated report**
   (acceptance criteria, scope, correctness, tests, CI, security,
   manifest accuracy). Call `orch run review` with `reviewer` set to
   the selection **currently in force**: the most recent
   `EscalateResult.reviewer` when an escalation has rerouted the issue
   since dispatch, or `DispatchResult.reviewer` otherwise.
   `orch run review` compares the submitted `reviewer` against the
   issue's current routing decision and refuses a mismatch;
   `orch run dispatch` cannot be re-run to refresh a stale value — it
   accepts only the `worktree-ready` phase, which a dispatched issue has
   already left, so you must track whichever value is current yourself:

   ```json
   {"schema_version": 4, "issue_number": N, "reviewed_head_oid": "...",
    "verdict": "approve|request-changes|needs-evidence", "summary": "...",
    "reviewer": {"model": "...", "variant": "..."},
    "judgments": [{"criterion": 1, "judgment": "satisfied|unsatisfied|wrong|unverified", "reason": "..."}],
    "verifications": [{"name": "...", "command": "...", "result": "...", "detail": "..."}]}
   ```

   Use `"no_variant": true` instead of `"variant"` when the routed reviewer
   selection is the bare provider/model.

   `judgments` is required and carries exactly one entry per acceptance
   criterion the issue holds: `criterion` is the criterion's 1-based
   position in the issue's approved acceptance criteria, `judgment` is
   one of `satisfied`, `unsatisfied`, `wrong`, `unverified`, and `reason` is the
   reviewer's own reason for that call, which the audit record keeps as
   an engine-owned `acceptance-criterion-<n>` verification you never
   supply yourself. The engine counts the criteria from its own state,
   so the request cannot decide how many it is answering — a missing,
   duplicated, or out-of-range criterion is refused before any mutation.
   On a risk-domain issue that count includes the engine-contributed
   blast-radius criterion, last in the list and judged on the same terms
   as every criterion the plan document supplied.
   A `verdict` of `approve` is accepted only when every criterion is
   judged `satisfied`. Before review v4, record `request-changes` otherwise
   was the only non-approving path; now use `needs-evidence` for an
   evidence-only stall, and `request-changes` for a finding that warrants
   changes or a wrong criterion, including when evidence is also missing.
   Transcribe the reviewer's per-criterion calls, never your own reading of its
   summary.

   Separate blockers from advisories. A blocker needs an unmet approved
   requirement, a failing required check, a materially false assurance, a
   weakened security boundary, or a credible risk of serious loss. For a
   risk-based blocker, ask for the concrete trigger in the supported
   environment, who or what is affected, plausible impact and recoverability.
   Safe retries and unsupported configurations are advisory unless a blocking
   ground applies. Carry advisories forward without expanding scope or another
   fix cycle. Reopen an accepted or materially addressed tradeoff only with new
   evidence that changes the assessment. Preserve the independent reviewer's
   verdict and judgments; if its rationale needs clarification, ask that
   reviewer rather than silently rewriting its verdict.

   Before another fix dispatch, get the smallest relevant evidence if a
   material trigger is uncertain. Ask the human for a scope decision before
   adding support for a new environment; re-plan and seek fresh approval if
   scope changes. A record-only correction needs no implementation pass: have
   a fresh routed reviewer check the corrected PR
   prose or caller evidence at the unchanged live head. Record the new review
   normally; required checks and authorization gates still apply.

   For an otherwise approving review, transcribe one `residual_risk` only
   if the routed reviewer explicitly named it for human acceptance:
   `{"name":"...","when":"...","impact":"...","recovery":"..."}`.
   Ordinary advisories need no acknowledgment; blocking findings, missing
   evidence and unsatisfied criteria cannot be named in place of a refusal.

   A criterion judged `wrong` is the needs-human outcome, and this one
   `orch run review` call makes it: the engine blocks the issue and
   flags it needs-human itself, and the result says so in `phase`,
   `wrong_criteria`, and `blocked_reason`. There is no second verb call
   to make — do not call `orch run escalate` for it and do not resume
   the executor. Instead surface the rejected criterion and reason to
   the human, together with the returned `blocked_reason`, and stop
   working the issue. When a `request-changes` requires a code fix, dispatch a
   fresh implementation subagent through OpenCode's `subagent` tool into the
   **same worktree** on the same branch: it fixes and pushes, then a **fresh**
   reviewer is dispatched (step 4) and `orch run review` is called again.

   For `needs-evidence`, identify every unverified criterion and its reason;
   all other criteria must be satisfied. The engine keeps `in-review`, records
   the full reviewed head and retained `review-evidence-<n>` receipt, and
   `orch run next` directs evidence collection plus fresh routed review, not a
   fix or merge. It spends no grant code-fix cycle and grants no new authority.
   Have the executor or Architect collect execution artifacts outside the
   OpenCode reviewer; its edit/shell denials remain unchanged. Follow
   `docs/review-evidence.md`: submit `execution_evidence` with criterion, full
   `head_oid`, stable `artifact` identity, `command`, `result`, `collected_by`
   and RFC3339 `collected_at`. The fresh routed reviewer must independently
   evaluate artifact/criterion fit and make every judgment. A same-head approval
   needs no fix commit; missing or other-head evidence cannot discharge pending
   criteria, which survive real fixes. Changed heads need new evidence and
   independent review. Attribution is not authentication; the engine validates
   structure/head/freshness, never executes supplied command text. Neither CI,
   human merge gates nor any role's existing permissions are waived.
   At #528, Review v3/v4 or approval-contract v2/v3 mismatches failed
   explicitly. #534 added contract v4, named risks v5, and the material
   criterion v6; Review stays v4. On mismatch, use the original engine and
   matching adapters or abort and seek fresh approval. Never migrate an active
   run or replace its installed engine to continue it.

   `orch run pr-open` is not reachable a second time, so
   `verifications` is optional and takes pr-open's input shape — use
   it to carry evidence re-run on the fix commit (e.g. tests re-run
   before requesting the next review) into the audit record. The same
   verification names as pr-open — `required-ci`, `merge`, `abandoned`,
   and `review-cycle-<n>` — are engine-owned and are rejected with
   `ErrBadRequest` before any mutation when supplied by a caller.
   A verification whose text describes the branch as a whole —
   commit counts, file counts, diff totals, or scope claims —
   becomes false as soon as the executor pushes a fix commit, and
   must be resubmitted on every subsequent review cycle under the
   same `branch-scope:`-prefixed `name` chosen at pr-open. This
   works because caller-supplied verification entries are
   replace-by-name upserts: submitting the same `name` again on
   `orch run review` re-stamps that entry at the live head and
   supersedes its stale text; the engine's own `review-cycle-<n>`
   entries are appended, not replaced, each cycle. A reviewer's
   non-blocking findings default to the backlog rather than into
   the current fix cycle, and are folded into the current cycle
   only when they sit inside text the blocking fix already
   touches. `approve` continues.

6. **CI** — `orch run ci` with
   `{"schema_version": 1, "issue_number": N}` records the honest
   tri-state required-CI result (never conflate no-checks with
   passing).

7. **Merge-report** — `orch run merge-report` with
   `{"schema_version": 1, "issue_number": N}` requires an approving
   last review and mergeable CI, and pins the PR's live head as the
   approved head. Before #528 the ordinary path could pin a newer head than
   the review; now both standard and manual-CI paths require the successfully
   recorded reviewed head to match the live head, with no pending evidence.
   Result: `pr_number`, `pr_url`, `head_oid`,
   `merge_strategy`, `ci` (`{state, required, total}`),
   `review_cycles`, `config_revision`, and `no_ci_statement` (present
   only when no required CI checks exist — show it plainly so "no CI
   gates this merge" is never silently implied).
   A named review risk adds `residual_risk` with its engine-issued `risk_id`.

8. **Merge gate** — present the full merge report, then ask, via OpenCode's
   `question` tool, **one** question — header `Merge gate`. This approval is
   **fresh for every PR**, never inherited.

   **Before named risks**, this question offered `Approve merge` / `Not yet`.
   **After**, keep those options for no-risk reports. When
   `residual_risk` is present, show its name, when it could arise, impact and
   recovery alongside the PR, full reviewed head and required CI evidence.
   In the same question, replace the affirmative option with
   `Accept risk and merge`; keep `Not yet`. Only an answer explicitly
   doing both authorizes the next step. A grant or manual CI exception
   cannot stand in for either decision.

9. **Merge** — on approval, call `orch run merge`:

   ```json
   {"schema_version": 1, "issue_number": N,
    "approval": {"pr_number": N, "head_oid": "...", "approved_by": "...",
                  "approved_at": "2026-07-12T00:00:00Z", "statement": "approve-merge"}}
   ```

   `pr_number` and `head_oid` are pinned to exactly what `merge-report`
   returned (drift is rejected — re-run `merge-report`). `statement` is
   the exact literal `approve-merge`.

   For `Accept risk and merge`, include
   `"risk_acceptance":{"risk_id":"<report risk_id>","statement":"accept-review-risk"}`
   inside `approval`, using that answer's actual approver and time and
   the report's repair number if present. Omit this field for no-risk
   reports. On interruption, retry only the exact recorded request while
   the review, head and repair are current. An already-MERGED named-risk
   PR can finish only from a prior recorded decision; acknowledgment does
   not supply one. See [named review risk acceptance](../../../../docs/named-review-risk.md).

10. **Cleanup** — **Before #547 (including v0.17.0):** `orch run cleanup` with
    `{"schema_version": 1, "issue_number": N, "statement": "cleanup-issue"}`
    removes the remote branch, executor and review worktrees, and local
    branch as one act. A running Code Mode invocation can block itself. The
    released unbound path recovered from a standalone foreground terminal.
    **After #547:** from the verified primary checkout, confirm the run ID and
    merged or abandoned issue from fresh `orch run status --json`. With cleanup
    confirmed, call `orch_cleanup` **directly**, not inside `execute`, with
    `{"schema_version":1,"run_id":"<confirmed run>","issue_number":N,"statement":"cleanup-issue"}`.
    Wait for the engine result `phase: "cleaned"` before continuing. For an
    activity hold, keep both checkouts unused, let the job finish, re-confirm
    the run and issue, then retry `orch_cleanup` directly from primary. If
    identity or ownership is unverifiable, preserve the work and inspect the
    refusal. The [standalone procedure](../../../../docs/worktree-cleanup.md#resume-normal-cleanup-from-a-standalone-terminal)
    is for the legacy unbound path only; it does not retain the direct tool's
    safeguards. A refusal is not completion.

11. **Complete** — once every issue is cleaned, call `orch run
    complete` with `{"schema_version": 1}` (run-level, no issue
    number). Result carries `run_id`, `merged`, `abandoned`,
    `returned_to`, `memhub_wrapup_due`. When `memhub_wrapup_due` is
    `true`, wrap up memhub (orch-architect: main checkout as cwd,
    Architect-only writes) before announcing the return to Assist.

### Opt-in human CI exception / already-merged recovery

Before named risks these paths could apply to any otherwise eligible issue.
After, both apply only when the current review has no named risk. For a named
risk, use the normal CI and human merge gate above.

Before #517, pending/failing required CI had no manual continuation and an
unpinned out-of-band merge remained blocked. Those remain the defaults. Only
after showing actual CI and the current run/issue/PR/full independently approved
reviewed head, ask the human explicitly whether to accept that CI and why.
Use OpenCode's `question` tool; never infer consent from a stalled runner, a
grant or an audit receipt.

Follow the exact stdin requests in `docs/manual-ci-exceptions.md` (`orch run help`
also describes them): schema-1 `merge-report` and `merge` accept `ci_exception`
with `run_id`, `issue_number`, `pr_number`, full `head_oid`, human `approved_by`,
actual `approved_at`, nonempty `reason`, current `repair_number` (zero if none)
and statement `accept-incomplete-ci`. The decision must follow current review
and repair. Show the unchanged CI and receipt, then obtain the **separate fresh
Merge gate confirmation** above; send ordinary `approve-merge` plus the explicit
`ci_exception` again. A receipt never supplies authority for a later request.

If the PR is already MERGED, ask instead to acknowledge that completed merge
and authorize closure/bookkeeping. Use `merge.merged_acknowledgment` with those
same fields, statement `acknowledge-already-merged-pr` and an actual decision
time **after the merge**; omit `approval` and `ci_exception`. It requires the
same independently approved reviewed head and can recover its specific
out-of-band-merge operational block; it does not invent prior approval.

New heads/reviews/repairs need new decisions. No probe/auth/transport failure,
unresolved human/secret block, independent review, criterion, grant stop, hook or
GitHub protection is waived. Show `ci_exception` / `manual_ci_audit` results.
Cleanup and completion still need their separate ordinary calls.

## Escalation

On unusual difficulty, reviewer uncertainty that could change the approved
outcome, or repeated weak-model failure, call `orch run escalate`:

```json
{"schema_version": 2, "issue_number": N, "trigger": "...", "detail": "..."}
```

`trigger` ∈ `scout-uncertainty`, `implementer-hard-execution`,
`weak-model-failure`, `reviewer-uncertainty`, `architectural-ambiguity`.
Result `kind`:

- `reroute` — carries a new `executor`/`reviewer` and `rationale`; on a
  chain of two or more reroutes on the same issue, each call's result
  fully replaces the routing decision, so this result is now the most
  recent `EscalateResult` and the only one describing the routing in
  force, for both roles even if only one changed. Before dispatching
  either through OpenCode's `subagent` tool into the **same worktree** (never a
  new one), confirm the new selection's exact model reference against a project
  `orch-*` agent definition under the same match rule as the dispatch steps
  above — **if no project definition matches the new selection, stop and tell
  the human — never dispatch a mismatched agent, and never report the routed
  selection as if it ran.**
- `return-to-architect` — the issue is blocked for human design work;
  report `reason` and do not push it forward yourself.

## Block and abandon

On a secret in the working tree, a hook failure, an auth problem, a
GitHub API failure, a validation failure, or anything else that stops
progress, call `orch run block`:

```json
{"schema_version": 2, "issue_number": N,
 "class": "secret|hook|auth|github|validation|other|human-decision", "detail": "..."}
```

A `secret` class **stops the entire run** (`run_stopped: true`): every
mutating verb but `block` itself is refused until the human runs
`orch abort` or `orch resume`. Report a secret-class block immediately
and prominently, and make no further verb calls for the run.

Before block v2 / resume v2, a later block replaced the reason and healthy
artifacts could recover every blocked issue. Now review wrong-criterion,
return-to-architect, secret, validation, other, and human-decision blocks stay
blocked until an explicit decision; only hook/auth/github and reconciliation
operational failures recover from observations. Generic failures never replace
an unresolved decision. Clearing a run stop with `orch resume --resume-stopped-run`
does not resolve an issue decision.

Read StatusDoc v4 for the issue's current `blocks` entry (its issue-local `id`,
`cause`, original `reason`, and optional `resolution`). Present the original
reason. Only after a human/Architect explicitly resolves that exact block while
keeping approved scope and criteria unchanged, call `orch run resolve-block`:

```json
{"schema_version": 1, "run_id": "...", "issue_number": N, "block_id": 1,
 "resolved_by": "...", "detail": "Decision and why approved work remains unchanged",
 "statement": "resolve-block-without-scope-change"}
```

Reject unsupported result versions: resolve-block v1, block v2, resume v2.
Resolution is recorded against the original block and leaves its phase blocked;
run `orch resume` afterward to reconcile artifacts. It does not reset attempts,
change criteria, authorize a merge, or bypass a stopped run. Changed scope or
criteria require aborting and returning through the plan gate for fresh approval.
Before resume v2, audit text could repopulate approved work; now edited GitHub
text cannot replace it. Legacy blocks without a cause require fresh plan approval,
not a guessed resolution. Preserve branches, worktrees and evidence throughout.

To abandon an issue without merging (closes its PR and issue, keeps
branch/worktree for cleanup), call `orch run abandon`:

```json
{"schema_version": 1, "issue_number": N, "reason": "...", "statement": "abandon-issue"}
```

`statement` is the exact literal `abandon-issue`. An abandoned issue
still needs `orch run cleanup` before `orch run complete` can succeed.
