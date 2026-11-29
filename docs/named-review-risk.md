# Accept a named review risk at the merge gate

Before, every ordinary review and merge used the same confirmation. Now a
routed independent reviewer can name **one** residual risk in an otherwise
valid approval. The human accepts that risk and approves the reviewed PR in
**one answer at the normal merge gate**. No new phase, GitHub administrator,
or second account is needed. No-risk reviews keep the ordinary confirmation,
including reviews that mention advisory findings without naming a risk for
acceptance.

## Review, show, ask

1. Transcribe the reviewer's schema-4 `orch run review` request as usual.
   If the reviewer named a risk that needs acceptance, include one
   `"residual_risk":{"name":"…","when":"…","impact":"…","recovery":"…"}`.
   Each field must be nonblank and at most 2,000 Unicode code points. Use
   the normal non-approving verdict for a blocking finding, missing evidence,
   or an unsatisfied or wrong criterion. Naming a risk grants no permission.
2. Run schema-1 `orch run merge-report` normally. Present the PR, full
   reviewed `head_oid`, actual required CI evidence (including the explicit
   no-checks statement when applicable), and all four fields of the optional
   `residual_risk`. Its engine-issued `risk_id` binds the description to the
   run, issue, PR, reviewed head, review cycle and repair generation.
3. At the existing **Merge gate**, ask **Accept risk and merge** / **Not
   yet** when the named risk is present. Otherwise ask **Approve merge** /
   **Not yet**. Only an actual affirmative answer in the host conversation
   explicitly doing both authorizes sending both assertions. The CLI checks
   the binding, not the person's identity.

For a named risk, send the ordinary schema-1 `orch run merge` request on stdin,
adding `risk_acceptance` **inside** the same approval. Use the current report
and actual human answer (the following values are illustrative):

```json
{
  "schema_version": 1,
  "issue_number": 123,
  "approval": {
    "pr_number": 124,
    "head_oid": "0123456789abcdef0123456789abcdef01234567",
    "approved_by": "<human who accepted and approved>",
    "approved_at": "2026-11-28T16:55:08.124Z",
    "statement": "approve-merge",
    "risk_acceptance": {
      "risk_id": "<residual_risk.risk_id from the current report>",
      "statement": "accept-review-risk"
    }
  }
}
```

If the report has a repair number, send it in `approval.repair_number`.
The actual decision time must follow the current review and any integration
repair and cannot be in the future. Keep fractional seconds when available,
so a same-second answer is not rounded to before the review. Omit
`risk_acceptance` when there is no named risk. The grant assertion,
`ci_exception` and `merged_acknowledgment` cannot authorize a named-risk
merge or its closure. Ordinary required CI,
independent review/evidence, dependencies, issue/run blocks and GitHub
protection still apply.

## Direct merge only

Before the direct-only check, the named-risk and no-risk paths both called
`gh pr merge --match-head-commit`. On a queue-required base, that command
can queue the PR or enable auto-merge even without `--auto`. Now only the
named-risk path uses the direct GitHub GraphQL `mergePullRequest` mutation
with the approved `expectedHeadOid`. It checks the exact open PR/head/base
and requires a known immediately mergeable GitHub state, no queue-required
base, no queue entry and no auto-merge request. Orch checks before recording
a new acceptance and again immediately before submission. Missing or
unverifiable state is a refusal; there is no enqueue, auto-merge, admin
override or fallback. GitHub still enforces its policies.

**Before and after:** Every submitted merge still needs a separate live PR
read confirming `MERGED` at the exact pinned head before delivery status,
issue closure, or a merged phase. This applies to ordinary human, grant,
manual-CI-approved and named-risk submissions, not just to the direct
mutation. A successful command or mutation response is not enough. If the
PR already reads `MERGED` on entry, no command is submitted; the applicable
exact-head and prior-authorization checks still apply. The distinct
no-risk acknowledgment only confirms an already-merged reviewed head.

Before the pending-merge check, a pinned `OPEN` PR could enter even
same-head repair without proving it had no queued or auto-merge operation.
Now **every** pinned-PR repair (with or without a named risk) refuses pending
or unverifiable merge state before clearing its existing authorization. An
idle queue-enabled base alone does not block repair. Pre-PR repair is
unchanged. Inspect GitHub if it refuses; don't use repair to clear
authorization or cancel a merge. GitHub observations are not atomic with
out-of-band actions; repeat the live checks after a change.

Before, an idle `OPEN` response could still let repair clear a named-risk
checkpoint after a direct request lost its response. Now a checkpoint for
the same live head also blocks repair. It was saved before submission: it
does not prove the request was sent, completed, or failed. An open PR with
no queue entry or auto-merge does not settle an unobserved direct result.
This also covers a refusal at the final check after the checkpoint was saved;
refusals before the checkpoint still leave repair available under its normal
preconditions.

## Routine audit writes

Before, the shared writer used by CI polling, fresh review, rerouting and
manual-CI recording did not check the open PR's protected history itself.
For example, CI could copy a changed issue receipt over the PR's original.
The next version checked both `review-evidence-N` and `risk-acceptance-N`
on both sides. If a write landed only on the issue and the exact retry
became stale, that left no way for routine CI or review to proceed.
Now acceptance is issue-only. The
shared writer still compares **every** `review-evidence-N` receipt in full
before writing either body, including older cycles and issues without a
current named risk. It refuses changes, missing copies and an unreadable
mirror. It also refuses any stray `risk-acceptance-N` on the PR, even an
exact copy, without removing it. An open PR without a managed record can
still receive its first mirror when there is no protected review evidence
to reconcile.

This is a history check, not a merge or review decision. Ordinary
`required-ci` and criterion snapshots can still change, and the specific
manual-CI receipt retry still converges. Without an open PR, the writer
still updates only the issue. A one-sided review-evidence receipt from an
interrupted review still needs the review recovery below, not CI polling.
An issue-only acceptance is normal audit history, not an incomplete mirror
or permission. Investigate unrelated tampering with the Architect rather
than repeatedly retrying or choosing one copy of review evidence.

## Interrupted review audit

Before, review reserved a cycle number and invalidated the old authorization
before the first audit write, but a failure before either write left a
permanent hole. After: it still invalidates first; it also marks the latest
reservation pending until both writes succeed.

Restore GitHub access, verify the PR is open and stable, and obtain a fresh
review from the routed independent reviewer with the normal judgments and
any required evidence. Submit it through `orch run review`. Orch reuses
only its latest pending slot if both audit bodies agree it was never
written and all earlier cycle records agree. If the attempt reached the
issue body, catch up the PR mirror before appending the fresh review, so
another interruption cannot lose the preceding record. Missing or
contradictory older history still requires investigation and restoration
from evidence, not a fabricated review or a request to drop the risk.
Before the protected-history check, a one-cycle mirror lag could hide
differences in older receipts. Recovery still requires matching older
cycle rows and full `review-evidence-N` receipts before either body is
changed. It used to compare acceptance receipts too; now it excludes
issue-only acceptances and refuses a stray PR-side acceptance. Only the
latest interrupted review rows may be absent from the mirror; ordinary
replaceable review snapshots can still differ.
`orch run next` points to this recovery.

## Interrupted merge and retention

Before, Orch wrote the exact risk, human's acceptance and approval, full
head, decision time and audit time to both the issue and open PR before saving
the receipt's digest locally. Now it records those same fields only on the
GitHub issue linked from the PR. Look there for `risk-acceptance-N`, where
`N` is the review cycle. After the existing preflight, Orch writes that
row once (or reuses the exact recorded row without a write), confirms the
PR is still open at the pinned head with its body unchanged, and saves the
same local checkpoint before submitting the direct merge. The issue's
acceptance survives body-limit rotation and remains after completion; it
does not count against the PR's body limit. Protected review evidence
still keeps its full contents in both bodies or fails the body limit.

Keep the exact request until the merge is complete. If interrupted, inspect
with `orch resume --dry-run`. On the still-current open PR, retry with the
same request: a write that never landed can append the row, a write that
landed is reused, and a different decision for that cycle is refused. An
unused row says only that the decision was recorded; it cannot reconstruct
human approval or prove submission or merge. If the request is lost before
the checkpoint, use the existing repair or moved-head resume path when
eligible, then get a fresh routed review, report and decision. The old
receipt remains as history and does not block CI or review.

After the checkpoint, a direct request may still be in flight. Preserve
the run and wait for a reliable live observation. Open-PR retries require
the exact request and recheck CI and direct eligibility. If you cannot
reconcile the result or the same head remains ineligible, investigate with
the Architect rather than clearing the checkpoint. If GitHub already shows
the PR merged at the expected head, only the same request with the matching
prior checkpoint and issue receipt can finish closure. A missing
checkpoint, even with an audit entry on GitHub, cannot be supplied or
reconstructed after the merge. Do not turn it into an acknowledgment.
If a delivered issue was reopened after completion, investigate the reopening
before cleanup; an exact retry of a recorded named-risk merge requires the
issue to remain closed.
A new review, changed head or integration repair needs a new report and
decision. Do not replay the old decision even when the new review names the
same risk.

After confirmed merge and issue closure, run ordinary, separately confirmed
cleanup and complete once all issues are cleaned. OpenCode still uses its
verified primary-session cleanup tool. The named-risk path has no separate
pause, administrator approval, automatic cleanup or completion.

## Compatibility and blast radius

The execution/approval contract moves from 4 to 5 so a risk-unaware engine
cannot execute a run that may contain a named risk. Older active runs remain
inspectable; finish with their original engine or abort and obtain fresh plan
approval. No migration. Review stays schema 4, merge/report schema 1, state 6,
manifest 5 and inspection wire versions unchanged. No-risk requests/results
keep their existing shapes. An older engine rejects unknown risk fields; an
older adapter's ordinary approval cannot silently accept a named risk.

| Element | Before → after and preserved behavior |
| --- | --- |
| `ReviewRequest`, `Review`, `bindReviewRisk`; `state.ResidualRisk`, `state.ReviewRisk` | No structured acceptance risk → one optional, nonblocking risk on a valid routed approval of a full head. The reviewer's identity, all judgments and pending execution evidence, repair checks, usage, verdicts and phases still work as before. The current risk is stored only after both review audit writes. The risk ID uses the actual cycle chosen after recovery. |
| `reviewEvidenceRecord`, `reviewEvidenceReceipt`, `checkReviewEvidenceReceipt`, `readinessReviewEvidence`, `reviewAuditCycles`, `recoverReviewCycle`, `priorReviewAudit` | Existing evidence-only and execution evidence receipts retain their semantics; any approval with a named risk also writes the full protected review receipt. Both copies and state must agree; this is not human approval. Before, an unwritten reserved cycle left a gap; a fresh routed review can now reuse only the empty latest reservation. After adding protected-history checks, issue-first catch-up compared older cycle rows plus both receipt kinds. Now it still compares the older cycles and full review evidence, ignores issue-only acceptances, and refuses stray PR acceptances. These rules apply to every verdict; strict current review/evidence/mirror checks remain. |
| `state.Issue`, `Run.validateIssues`, `reviewDigest`, `ReviewAuditPending`, state load/save and status/issue-context projections | Add optional current risk, acceptance digest and pending-audit marker, not a new phase or schema. All state readers/writers share risk/head and pending-audit validation, and both new digests use the same complete SHA-256 format. Atomic save, all existing phase/repair/block constraints and ordinary state projections hold. Status/issue-context expose optional data and do not authorize anything. |
| `ContractVersion`, `ExecutionConfig`, plan/activation approval and `checkExecutionConfig` | Contract 4 → 5 for **every** lifecycle verb, resume and execution preflight, not only review or merge. Checkout/repository binding, profile/routing/configuration checks, the effective fingerprint and no-hot-migration rule are unchanged. |
| `MergeReport`, `MergeReportResult`, `mergeReportResult`, `readRiskReview`, `checkRiskReviewMirror`, `confirmRiskPR` | Open PR, exact approved live review, no pending evidence, required CI and head pin remain. Named reports still compare the review audit and bracket it and the CI probe with live PR reads. Before, the comparison required both acceptance copies except on an exact partial retry. Now it compares the issue without acceptance rows to the actual PR; there is no partial-acceptance exception. Only named paths require the named audit check or reject a human CI exception here; ordinary and manual no-risk reports remain. |
| `MergeApproval`, `RiskAcceptance`, `RiskAcceptanceStatement`, `checkRiskApproval`, `Merge`, `prepareRiskMerge`, `riskMergeRetryGuidance`, `finishMerge`, `mergeResult`, `MergeResult` | Named risks add the bound combined assertion and pre-merge checkpoint. Before, submission needed both receipt writes; now it needs the full issue receipt, an unchanged open PR at the pinned head, and the same durable checkpoint. An exact retry does not rewrite the receipt, and a changed decision is refused. A direct error remains unconfirmed. Already-MERGED retries still require the exact request and matching prior checkpoint and issue receipt. A completed repeat does not redo closure. Ordinary approval/pin/head checks, GitHub confirmation, status, closure and merge observations remain. The result still exposes the issue acceptance and retains manual CI audit fields. Only the named gate excludes the grant and manual CI. |
| `ghops.MergePR`, `MergePRDirect`, `directMergeMutation`, `directMergeTarget`, `CheckDirectMerge`, `readPRMergeState`, `prMergeState`, `prMergeStateQuery`, `CheckNoPendingMerge` | Ordinary submissions keep the existing strategy flags and matching head; named-risk submissions switch to direct-only after a fresh GitHub queue/auto-merge/eligibility check. The expected-head guarantee and separate post-command GitHub confirmation still apply to **all** submissions. Only pinned-PR repair and named-risk merge use the new authenticated probe. |
| `GH.graphql`, `ActivationRepo.graphql` and its activation callers | The existing explicit-host GraphQL transport is now shared with the direct-path and repair operations. Activation stays node-bound with identical request/response and partial-error handling; validated PR identity, no fallback and no admin/auto-merge/queue mutation apply to the new path. |
| `riskAcceptanceRecord`, `riskAcceptanceName`, `riskAcceptanceReceipt`, `checkRecordedRiskAcceptance`, `riskAcceptanceNamePattern`, `rejectEngineOwnedNames`, `upsertCapped` | All numbered `risk-acceptance-N` names remain engine-owned in **both** caller-evidence inputs, not just one receipt or one verb. Before, both copies consumed body space; now the linked issue alone retains the full acceptance, and the PR limit does not count it. Only the issue receipt is read against the existing digest. Both copies of review evidence, protected manual CI details and ordinary rotation remain. Manifest schema/render and its non-cryptographic provenance limit are unchanged. |
| `prAuditManifest`, `writeManifest`, `checkProtectedReviewMirror`, `protectedReviewReceipts`, `sameReadinessAudit`, `PROpen` | Before, mirroring could overwrite protected history, then the guard required matching copies of both kinds. Now **every** audit PR rendering path (creation, routine writes, review catch-up and manual-CI body-limit preflight) uses one projection without acceptances. Issue-vs-PR checks project only the issue; they never hide a stray PR receipt. All routine open-PR writers still require equal full review-evidence receipts before either body write. Ordinary snapshots, manual-CI receipts, prose outside the managed region, caps and issue-only writes are unchanged. |
| `CI` and ordinary `Review` | CI still replaces `required-ci` and converges a CI-only interruption. Fresh review still reserves then appends the cycle and relevant evidence; pending review recovery still catches up only its known interrupted delta. Issue-only acceptances no longer obstruct these paths or get mirrored. A stray PR acceptance or conflicting dual evidence refuses body writes; the pending cycle remains subject to normal recovery checks. |
| `escalateReroute`, `recordManualCI`, `observeManualCI` | Rerouting keeps its state/role order and uses the same guard and projection. Manual CI still reconciles only its own receipt difference; its comparison and size preflight use the projected issue record without weakening the review-evidence check or ignoring stray PR acceptances. Issue-only closed/merged handling is unchanged. |
| `acknowledgeMerged`, `reconcilePROpen`, `reconcileAwaitingMerge`, `riskMergedWithoutAcceptanceReason`, `applyOutcome`, `reconcileMerged` | No-risk acknowledgment and resume reasons/recovery still hold. Named-risk acknowledgment cannot replace acceptance; resume preserves an awaiting-merge exact retry with a prior checkpoint or blocks a merge observed without one. It directs that retry even when the checkpointed PR is open. Resume never adopts approval, and head demotion still clears the current risk/decision binding. The remaining issue-only receipt no longer blocks new CI and review. Reopened named-risk deliveries still need investigation instead of a retry that cannot close them. |
| `Repair` and `escalateReroute` | Existing authorization, worktree and state rules remain. Eligible repair invalidates the named decision even at the same head; now the surviving issue-only receipt does not obstruct CI or fresh review afterward. Every pinned-PR repair still refuses pending or unverifiable queue/auto-merge state or a named-risk checkpoint even if the PR appears idle. Pre-PR repair is unchanged. A named review cannot be carried forward with a new routing decision. Fresh review is needed; no existing evidence requirements are weakened. Historical receipts remain. |
| `nextIssue`, `Readiness`, `finishReadiness`, `riskApprovalGuidance`, existing CLI/MCP read-only consumers | Ordinary guidance is unchanged for no risk except for interrupted audits, which point to fresh routed review. Named guidance requires both decisions, or the exact recorded request instead of fresh approval/repair when checkpointed. Readiness still shows a risk only with current dual review evidence; it formerly compared acceptance receipts as well, now it expects them only on the issue and rejects a stray PR copy. It does not preflight direct-merge policy. No inspection supplies acceptance, authority, risk-clearing, grants or GitHub writes. |
| `runUsage`, Claude/Codex/OpenCode Delivery skills and both reviewer definitions per host, Claude grants guide and repository docs | Source guidance describes the same one human gate with a conditional positive answer; the usual per-host presentation, ordinary advisories, scope rules and permissions remain. The grant and manual CI recovery descriptions retain their before/after limits. No adapter runtime or package changes. |
| Public CLI fixtures, repair/compatibility/receipt tests, `CheckSelectionWireVersions`, `CheckNamedReviewRiskGuidance`, `statementConstants` and the three host test callers | Deterministic local Git and scripted GitHub still cover normal completion, no-risk behavior, denials, deferred/unverified/pending operations, independent confirmation and interrupted reviews. Receipt fixtures now exercise lost issue responses, exact reuse, changed decisions, failed checkpoint saves, pre-checkpoint PR changes, tampered checkpointed rows, and repair/head drift followed by new CI and review. Stray PR acceptances and changed or missing review evidence are refused; manual CI still converges, and the issue acceptance does not use PR body capacity. Possible in-flight submission still blocks same-head repair; confirmed exact closure still differs from an out-of-band merge with no checkpoint. The shared literal check still requires every host's exact acceptance statement. No hosted test operations or provider requests. |

Unchanged: repair/decision authority, shared run serialization, guards/hooks,
required CI parser and eligibility, grant budgets, configured merge strategy,
issue-close confirmation, cleanup, completion,
dependencies, configuration, release/install and GitHub protections.
