# Working under an autonomy grant

Read this only while an autonomy grant is active (`orch grant` shows it; the
SessionStart hook names it) or when the user asks to set one up. A grant lets
the Architect approve the gates it covers (`plan`, `merge`, `wrap-up`), within
terms the user approved.
Without an active grant every gate stays with the user exactly as the
orch-delivery skill describes. Everything else in orch-delivery still applies;
this file only changes who approves and what you do when you must stop.

## What a grant never covers

Abandoning an issue, resolving a block, resuming a stopped run, evaluation-run
approvals, `memhub review accept`, machine-global memhub writes, releases and
tags, and creating or widening a grant. Those stay with the user.

## Setting up a grant

Only when the user asks for one.

1. Draft a Proposal (`schema_version: 1`): `scope` (named items, each
   `{name, description}`), `gates` (any of `plan`, `merge`, `wrap-up`),
   `expires_at`, `run_limit`, `merge_limit`, optional `fix_cycle_limit` and
   `context_threshold_tokens`, and `relay_permission_mode`.
2. Pipe it to `orch grant preview` (writes nothing). It prints the complete
   terms and a `digest`.
3. Show the user every term and the digest, then ask them to approve. Make no
   change to the proposal after previewing; a changed term needs a new preview.
4. Tell the user to add one exact allow rule for the relay to their own
   `~/.claude/settings.json`, under `permissions.allow`:
   `Bash(orch grant relay)`. The permission classifier refuses a session that
   adds its own allow rule, so never add or edit that rule yourself. Ask them
   to confirm it is in place.
5. On approval, pipe a CreateRequest to `orch grant create`:

   ```json
   {"schema_version": 1, "terms": { "...": "the previewed terms, unchanged" },
    "approval": {"grant_digest": "sha256:...", "approved_by": "...",
                 "approved_at": "2026-07-12T00:00:00Z",
                 "statement": "approve-autonomy-grant"}}
   ```

   `grant_digest` is the preview's `digest`; `approved_by` and `approved_at`
   follow the activation rules in orch-delivery. The create must run in the
   session whose `CLAUDE_CODE_SESSION_ID` equals `terms.session_id`.

`orch grant revoke` ends a grant; only the user asks for that.

## Approving inside the grant

Build the plan and gate it as usual. Then, instead of asking the user, approve
yourself only when all of these hold; otherwise take the normal user gate.

- The grant covers the gate, and the plan stays within its scope. Every issue's
  `objective` begins with `Grant scope item: <name>.`, where `<name>` is the
  exact name of the one scope item the issue serves, so the audit record names
  it. An issue that serves no scope item cannot be self-approved.
- No issue declares a risk domain. The grant cannot approve such a plan; it
  waits for the user's plan gate.

When the run starts, whether the grant or the user approved the plan, work out
each issue's merge path now and tell the user (see "Telling the user"). The
engine refuses a grant merge for these reasons you can know before dispatch:

- A person activated the run. The engine refuses every grant merge in a run
  a person approved, so every merge in it comes to the user. This covers any
  plan with an issue that declares a risk domain, since the grant cannot
  approve that plan.
- The issue is routed to the downgraded reviewer.
- The issue's expected change touches a grant-protected path. That is the
  built-in floor every repository gets plus the repository's own committed
  list. The floor protects, by file name at any depth, `CLAUDE.md`,
  `AGENTS.md`, `.gitignore`, `.gitattributes`, the host harness files
  `.mcp.json`, `opencode.json` and `opencode.jsonc`, and a fixed set of
  dependency manifests, lockfiles, build wrappers, registry settings and
  install, build or release scripts (`go.mod`, `package.json`, `Cargo.lock`,
  `*.csproj`, `requirements*.txt`, `Gemfile`, `gradlew`, `.npmrc`, `Makefile`,
  `install.sh`, `.goreleaser.yml` and the like; the survey methodology in
  `orch-setup` lists them all); everything in a host harness directory
  `.claude`, `.codex` or `.opencode` at any depth; and, at the repository
  root, `.github/workflows`, `.github/actions`, `LICENSE` and `.orchestrator`.
  Before #412 the floor did not cover the host harness files and
  directories, `.github/actions` or manifests such as `Gemfile`, `pom.xml`
  and `go.work`, and this paragraph said it covered every common dependency
  manifest; it never did, and a manifest it does not list is still not
  covered. The repository's list is
  the `[protected]` section of its committed `.orchestrator/config.toml`: each
  path with a one-line reason, a directory covering everything under it.
  Before #397 it was one compiled list in `internal/grant/protected.go`,
  written for Orch's own source (the grant code, the merge and gate engine,
  `GRANTS.md`, hooks, agents, routing, state, the manifests, CI workflows,
  `CLAUDE.md`, `.orchestrator`, and the like) and the same in every
  repository; now Orch's own source is protected only through Orch's own
  committed list, and until Orch commits one a grant cannot run there.

A repository whose committed config has no `[protected]` section, or one
approved under a survey methodology version other than the binary's, cannot
use a grant at all: `orch grant preview` and `orch grant create` refuse, and a
grant merge stops for the user. The refusal names `/orch:configure`, the
command through which the repository's list is surveyed and approved.

Other refusals only show up later (an escalation or block in the issue's
history, a spent merge budget, required CI not passing); handle those when they
occur.

**Before #534:** the grant plan activation example used only the digest and
grant assertion, with no checkout or GitHub target. **After #534:** use the
same schema-3 `ActivationRequest` as a human approval. Pass the identical gated
`PlanDoc` (shown as `{}` below) and copy `GateDoc.plan_digest` and the entire
`GateDoc.target` exactly, including the GitHub repository ID. Target checks
apply to every activation, not just the human gate. Grant-specific eligibility
and the approver/statement below are unchanged:

```json
{
  "schema_version": 3,
  "plan": {},
  "approval": {
    "plan_digest": "sha256:...",
    "target": {
      "checkout": "/absolute/path/to/primary", "checkout_id": "sha256:...",
      "github": {"host": "github.com", "owner": "owner", "repository": "repo", "id": "R_kgDOAAAAAQ"}
    },
    "approved_by": "grant:<id>",
    "approved_at": "2026-07-12T00:00:00Z",
    "statement": "grant-approve-and-enter-delivery"
  }
}
```

Merge is the same request as a human merge approval, with:

```json
"approval": {"pr_number": N, "head_oid": "...", "approved_by": "grant:<id>",
             "approved_at": "2026-07-12T00:00:00Z",
             "statement": "grant-approve-merge"}
```

`<id>` is the grant's id. Still present the full merge report and judge it
yourself before approving; the approval is fresh for every PR.

Before named risks, the grant could approve any merge that cleared its
existing stops. After, a report with `residual_risk` goes directly to the
ordinary human merge gate, even in a grant-activated run. Do not submit grant
approval for it; ask the human to accept the named risk and approve the exact
PR head in the same answer. All existing grant stops still apply to no-risk
reports.

A refused grant approval fails with "autonomy grant cannot approve this: ...".
That decision now waits for the user: present stderr verbatim, notify, and
continue with independent issues. Never retry it as a human approval. The same
applies when the review that passes the grant's fix-cycle limit (the third
under the default of 2) is still non-approving and blocks the issue as a human
decision; only the user resolves that.

## Judgment stops

Stop on any of these. Each blocks only the affected issue (`orch run block`,
class `human-decision`, the request shape in orch-delivery); independent issues
continue.

- An acceptance criterion that looks wrong or unsatisfiable.
- Work that needs a scope change, a new dependency, or anything the grant does
  not name.
- An architectural choice with more than one reasonable answer.
- Anything you would have asked the user about in a manual run.

## Telling the user

On every stop, when the grant ends, at the start of each run under an active
grant, and at each run's completion, send a PushNotification and give a
decision packet: what stopped, why, the options, and your recommendation. At
each run's completion, also list the PRs merged under the grant.

At the start of a run, the notification is the per-issue merge statement: for
each issue, whether the grant can approve its merge or it will come to the
user, and why. Send it even when the grant approved the plan and no person
saw a plan gate, so the user knows in advance which merges will wait for them.

## Wrap-up and relay

When the grant covers the `wrap-up` gate, you approve your own wrap-up drafts.
When it does not, the user approves the wrap-up drafts as usual, and a relay
waits for that wrap-up. Facts and decisions stay staged for the user's `memhub review accept`. Never make machine-global memhub
writes, and leave architecture-narrative updates for the user. Make no git
commit for the wrap-up.

Relay at each run's completion, and whenever the threshold hook says to relay
at the next stopping point (no subagent in flight, no verb half-done). In order:

1. Wrap up.
2. Log a handoff session note recording anything in flight that Orch's run
   state does not hold.
3. Run `orch grant relay`. It hands the grant to a background successor and
   prints whether this session is a background session, an interactive session,
   or one whose kind could not be determined.
4. Your last message says you handed off and this session should not be used
   again. Then stop using the session. A background holder cannot stop itself,
   so its successor stops it with `claude stop` (which keeps the conversation)
   when the successor starts: the relay may be a background holder's last
   action, and the successor may stop it before it sends a last message. An
   interactive holder is never stopped by Orch, and a holder of undetermined
   kind may not be: the last message tells the user to `/exit` it.

If `orch grant relay` fails, the holder is unchanged: this session still holds
the grant. Keep working in it and do not stop. Notify the user with a decision
packet that reports the failure, and check `claude agents` for a stray session.

A newly started session that holds the grant reads the latest handoff session
note before acting. If its session context says Orch could not stop the
previous holder, it runs the `claude stop` command that context names (never
`claude rm`); if the previous holder is interactive, it asks the user to
`/exit` it.
