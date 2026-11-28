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

## Interrupted merge and retention

Before any merge attempt, Orch writes the exact risk, human's acceptance and
approval, full head, decision time and audit time to the issue and open PR.
Only after both writes and a subsequent observation of that PR as still open
does it save the receipt's digest locally. The audit entry
`risk-acceptance-<review cycle>` survives normal body-limit rotation and
remains on the issue after completion. Both the review receipt and acceptance
retain their full contents or fail closed if the body cannot fit them.

Keep the exact request until the merge is complete. If interrupted, inspect
with `orch resume --dry-run`, then retry only that recorded decision for the
still-current review/head/repair. An interrupted issue-first audit alone can
be completed on an open PR using the exact original request. Open-PR retries
recheck CI and never duplicate the receipt. If GitHub already shows the PR
merged at the expected head, only the same request with the matching prior
checkpoint and receipt can finish closure. A missing checkpoint, even with
an audit entry on GitHub, cannot be supplied or reconstructed after the
merge. Preserve the run and investigate; do not turn it into an acknowledgment.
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
| `ReviewRequest`, `Review`, `bindReviewRisk`; `state.ResidualRisk`, `state.ReviewRisk` | No structured acceptance risk → one optional, nonblocking risk on a valid routed approval of a full head. The reviewer's identity, all judgments and pending execution evidence, repair checks, usage, verdicts and phases still work as before. The current risk is stored only after both review audit writes. |
| `reviewEvidenceRecord`, `reviewEvidenceReceipt`, `checkReviewEvidenceReceipt`, `readinessReviewEvidence` | Existing evidence-only and execution evidence receipts retain their semantics; any approval with a named risk also writes the full protected receipt. The issue/PR and state must agree. It is not human approval. |
| `state.Issue`, `Run.validateIssues`, `reviewDigest`, state load/save and status/issue-context projections | Add optional current risk and its acceptance digest, not a new phase or schema. All state readers/writers share risk/head validation, and both new digests use the same complete SHA-256 format. Atomic save, all existing phase/repair/block constraints and ordinary state projections hold. Status/issue-context expose optional data and do not authorize anything. |
| `ContractVersion`, `ExecutionConfig`, plan/activation approval and `checkExecutionConfig` | Contract 4 → 5 for **every** lifecycle verb, resume and execution preflight, not only review or merge. Checkout/repository binding, profile/routing/configuration checks, the effective fingerprint and no-hot-migration rule are unchanged. |
| `MergeReport`, `MergeReportResult`, `mergeReportResult`, `readRiskReview`, `confirmRiskPR` | Open PR, exact approved live review, no pending evidence, required CI and head pin remain. Named reports additionally reconcile the review audit and bracket it and the CI probe with live PR reads. Only named paths require this added audit check or reject a human CI exception here; no-risk normal and manual reports remain. |
| `MergeApproval`, `RiskAcceptance`, `RiskAcceptanceStatement`, `checkRiskApproval`, `Merge`, `prepareRiskMerge`, `finishMerge`, `mergeResult`, `MergeResult` | Ordinary approval/pin/head match, GitHub confirmation, closure, status and merge observation remain. Named risks add the bound combined assertion and pre-merge checkpoint. Already-MERGED retries require the exact original request and proof; a completed exact retry does not emit another receipt or redo closure. The result exposes the recorded risk acceptance when present and preserves manual CI audit fields. Only the named gate excludes the grant and manual CI. |
| `riskAcceptanceRecord`, `riskAcceptanceName`, `riskAcceptanceReceipt`, `checkRecordedRiskAcceptance`, `riskAcceptanceNamePattern`, `rejectEngineOwnedNames`, `upsertCapped`, `sameReadinessAudit`, `checkRiskReviewMirror` | All numbered `risk-acceptance-N` names are engine-owned in **both** caller-evidence inputs, not just one receipt or one verb. Risk/evidence receipts survive body rotation in both bodies; other existing detail caps and protected manual CI receipts remain. Mirrors still compare evidence, allowing only a missing current PR receipt on exact pre-checkpoint retry. Manifest schema/render and its non-cryptographic provenance limit are unchanged. |
| `acknowledgeMerged`, `reconcilePROpen`, `reconcileAwaitingMerge`, `riskMergedWithoutAcceptanceReason`, `applyOutcome` | No-risk acknowledgment and resume reasons/recovery still hold. Named-risk acknowledgment cannot replace acceptance; resume preserves an awaiting-merge exact retry with a prior checkpoint or blocks a merge observed without one. Resume never adopts approval, and head demotion clears the current risk/decision binding without erasing receipts. |
| `Repair` and `escalateReroute` | Existing authorization, worktree and state rules remain. Repair invalidates the named decision even at the same head; a named review cannot be carried forward with a new routing decision. Fresh review is needed; no existing evidence requirements are weakened. Historical receipts remain. |
| `nextIssue`, `Readiness`, `finishReadiness`, `riskApprovalGuidance`, existing CLI/MCP read-only consumers | Ordinary guidance unchanged for no risk. Named guidance says both decisions are required; readiness shows the risk only with current review evidence. No inspection supplies acceptance, authority, risk-clearing, grants or GitHub writes. |
| `runUsage`, Claude/Codex/OpenCode Delivery skills and both reviewer definitions per host, Claude grants guide and repository docs | Source guidance describes the same one human gate with a conditional positive answer; the usual per-host presentation, ordinary advisories, scope rules and permissions remain. The grant and manual CI recovery descriptions retain their before/after limits. No adapter runtime or package changes. |
| Public CLI fixtures, compatibility and receipt tests, `CheckSelectionWireVersions`, `CheckNamedReviewRiskGuidance`, `statementConstants` and the three host test callers | Add deterministic local-git/scripted-GitHub coverage for normal completion, no-risk compatibility, denied approvals, retry and stale bindings, and cross-host wire/gate instructions. The shared literal check requires every host to use the engine's exact risk-acceptance statement. No pre-existing assertions removed, hosted test operations or provider requests. |

Unchanged: repair/decision authority, shared run serialization, guards/hooks,
required CI parser and eligibility, grant budgets, merge strategy and
`--match-head-commit`, issue-close confirmation, cleanup, completion,
dependencies, configuration, release/install and GitHub protections.
