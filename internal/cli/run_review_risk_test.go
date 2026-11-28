package cli

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kninetimmy/orch/internal/lockfile"
	"github.com/kninetimmy/orch/internal/manifest"
	"github.com/kninetimmy/orch/internal/run"
	"github.com/kninetimmy/orch/internal/state"
)

const fixtureRisk = "A worker may need restart after an interrupted upgrade"

func nameReviewRisk(t *testing.T, env Env, gh *ciExceptionGitHub) {
	t.Helper()
	ciExceptionInvoke(t, env, "review", namedRiskReview(t, env, gh), ExitOK, "")
}

func namedRiskReview(t *testing.T, env Env, gh *ciExceptionGitHub) run.ReviewRequest {
	t.Helper()
	issue := ciExceptionState(t, env.RepoRoot).Run.Issues[0]
	return run.ReviewRequest{
		SchemaVersion: 4, IssueNumber: 1, ReviewedHeadOID: gh.head, Reviewer: issue.Decision.Reviewer,
		Verdict: "approve", Summary: "Independently checked the fixture",
		Judgments: []run.CriterionJudgment{{Criterion: 1, Judgment: "satisfied", Reason: "exercised the fixture"}},
		ResidualRisk: &state.ResidualRisk{
			Name: fixtureRisk, When: "Power loss between upgrade steps",
			Impact: "Background work stops", Recovery: "Restart the worker and check its status",
		},
	}
}

func riskMergeReport(t *testing.T, env Env) run.MergeReportResult {
	t.Helper()
	out := ciExceptionInvoke(t, env, "merge-report", run.MergeReportRequest{SchemaVersion: 1, IssueNumber: 1}, ExitOK, "")
	var report run.MergeReportResult
	if err := json.Unmarshal(out, &report); err != nil || report.ResidualRisk == nil {
		t.Fatalf("expected named risk in merge report: %s err=%v", out, err)
	}
	return report
}

func riskMergeRequest(t *testing.T, report run.MergeReportResult) run.MergeRequest {
	t.Helper()
	// A fixed offset from the recorded review is after that event and before
	// this fixture's next command (the public CLI owns the clock).
	at, err := time.Parse(time.RFC3339Nano, report.ResidualRisk.ReviewedAt)
	if err != nil {
		t.Fatal(err)
	}
	return run.MergeRequest{SchemaVersion: 1, IssueNumber: report.IssueNumber,
		Approval: run.MergeApproval{PRNumber: report.PRNumber, HeadOID: report.HeadOID, ApprovedBy: "fixture-owner",
			ApprovedAt: at.Add(time.Nanosecond), Statement: "approve-merge", RepairNumber: report.RepairNumber,
			RiskAcceptance: &run.RiskAcceptance{RiskID: report.ResidualRisk.RiskID, Statement: "accept-review-risk"}}}
}

func riskReceipt(t *testing.T, body string) manifest.Verification {
	t.Helper()
	var receipt manifest.Verification
	for _, v := range ciExceptionManifest(t, body).Verifications {
		if strings.HasPrefix(v.Name, "risk-acceptance-") {
			if receipt.Name != "" {
				t.Fatal("duplicate named risk acceptance")
			}
			receipt = v
		}
	}
	return receipt
}

func riskReadiness(t *testing.T, env Env) run.ReadinessDoc {
	t.Helper()
	var stdout, stderr bytes.Buffer
	env.Stdout, env.Stderr, env.Stdin = &stdout, &stderr, blockingReader{t: t}
	if code := Run([]string{"run", "readiness", "--issue", "1", "--json"}, env); code != ExitOK {
		t.Fatalf("readiness exit=%d stderr=%s", code, stderr.String())
	}
	var doc run.ReadinessDoc
	if err := json.Unmarshal(stdout.Bytes(), &doc); err != nil || doc.Merge.Authorized {
		t.Fatalf("invalid or authorizing readiness: %s err=%v", stdout.String(), err)
	}
	return doc
}

func TestNamedReviewRiskCLIRequiresBothDecisions(t *testing.T) {
	env, gh := ciExceptionFixture(t)
	nameReviewRisk(t, env, gh)
	gh.bucket = "pass"
	report := riskMergeReport(t, env)
	risk := report.ResidualRisk
	if report.PRNumber != 10 || report.PRURL != "https://github.com/o/r/pull/10" || report.HeadOID != gh.head ||
		len(report.CI.Required) != 1 || report.CI.Required[0].Link != "https://checks/test" || report.CI.State != "passing" ||
		risk.Name != fixtureRisk || risk.When != "Power loss between upgrade steps" || risk.Impact != "Background work stops" ||
		risk.Recovery != "Restart the worker and check its status" || risk.RiskID == "" {
		t.Fatalf("merge report did not identify the risk with the reviewed PR and passing CI: %+v, %+v", report, risk)
	}
	req := riskMergeRequest(t, report)
	missing := req
	missing.Approval.RiskAcceptance = nil
	before := gh.mutations
	ciExceptionInvoke(t, env, "merge", missing, ExitError, "named review risk")
	if gh.mutations != before || gh.mergeAttempts != 0 {
		t.Fatal("merge confirmation without risk acceptance changed GitHub")
	}

	gh.failMirror = true
	ciExceptionInvoke(t, env, "merge", req, ExitError, "scripted partial mirror failure")
	receipt := riskReceipt(t, gh.issueBody)
	if receipt.Name == "" || riskReceipt(t, gh.prBody).Name != "" || gh.mergeAttempts != 0 {
		t.Fatal("merge ran without a completed audit")
	}
	gh.checkMergeAttempt = func() {
		if receipt.CommitOID != gh.head || receipt.Result != "accept-review-risk" ||
			riskReceipt(t, gh.issueBody) != receipt || riskReceipt(t, gh.prBody) != receipt {
			t.Fatal("a merge was attempted before both bodies held the original receipt")
		}
		var record struct {
			Approval run.MergeApproval
			Risk     state.ReviewRisk
		}
		if err := json.Unmarshal([]byte(receipt.Detail), &record); err != nil || record.Approval.ApprovedBy != "fixture-owner" ||
			!record.Approval.ApprovedAt.Equal(req.Approval.ApprovedAt) || record.Risk != *risk {
			t.Fatalf("durable receipt lost the named risk or human decision: %s err=%v", receipt.Detail, err)
		}
	}
	gh.failMerge = true
	ciExceptionInvoke(t, env, "merge", req, ExitError, "GitHub branch protection refused merge")
	gh.failMerge = false
	gh.failRead = "issue close 1"
	ciExceptionInvoke(t, env, "merge", req, ExitError, "scripted authentication/transport failure")
	gh.failRead = ""
	if gh.prState != "MERGED" || gh.issueState != "OPEN" {
		t.Fatal("closure interruption did not leave a merged PR and open issue")
	}
	if out := ciExceptionInvoke(t, env, "resume", nil, ExitOK, ""); !bytes.Contains(out, []byte("exact recorded risk acceptance")) {
		t.Fatalf("resume did not direct the exact merge retry: %s", out)
	}
	changed := req
	changed.Approval.ApprovedBy = "different-fixture-owner"
	before = gh.mutations
	ciExceptionInvoke(t, env, "merge", changed, ExitError, "exact recorded named review risk acceptance")
	if gh.mutations != before {
		t.Fatal("different approval mutated the already-merged PR or issue")
	}
	out := ciExceptionInvoke(t, env, "merge", req, ExitOK, "")
	if !bytes.Contains(out, []byte(receipt.Name)) || gh.mergeAttempts != 2 || gh.issueState != "CLOSED" {
		t.Fatalf("exact retry did not complete ordinary closure: %s", out)
	}
	before = gh.mutations
	ciExceptionInvoke(t, env, "merge", req, ExitOK, "")
	if gh.mergeAttempts != 2 || gh.mutations != before || riskReceipt(t, gh.issueBody) != receipt {
		t.Fatal("exact repeat after completion attempted a merge, mutated GitHub or duplicated the acceptance")
	}
	completeRiskFixture(t, env, gh)
}

func completeRiskFixture(t *testing.T, env Env, gh *ciExceptionGitHub) {
	t.Helper()
	ciExceptionInvoke(t, env, "complete", run.CompleteRequest{SchemaVersion: 1}, ExitError, "not cleaned")
	ciExceptionInvoke(t, env, "cleanup", run.CleanupRequest{SchemaVersion: 1, IssueNumber: 1, Statement: "cleanup-issue"}, ExitOK, "")
	out := ciExceptionInvoke(t, env, "complete", run.CompleteRequest{SchemaVersion: 1}, ExitOK, "")
	owner, err := lockfile.Inspect(env.RepoRoot)
	if !bytes.Contains(out, []byte(`"merged": 1`)) || err != nil || owner != nil ||
		ciExceptionState(t, env.RepoRoot).Mode != state.ModeAssist || lookupTestGit(t, env.RepoRoot, "rev-parse", "HEAD") != gh.head {
		t.Fatalf("ordinary cleanup and completion did not return to Assist at the delivered head: %s err=%v", out, err)
	}
}

func TestNamedReviewRiskCLIRejectsAlreadyMergedWithoutPriorAcceptance(t *testing.T) {
	for _, name := range []string{"before acceptance", "during audit"} {
		t.Run(name, func(t *testing.T) {
			env, gh := ciExceptionFixture(t)
			nameReviewRisk(t, env, gh)
			gh.bucket = "pass"
			req := riskMergeRequest(t, riskMergeReport(t, env))
			if name == "during audit" {
				// GitHub races the reread after both writes. Both bodies now
				// hold the exact receipt, but the attempt was not checkpointed.
				gh.mergeOnPRRead = gh.prReads + 3
				ciExceptionInvoke(t, env, "merge", req, ExitError, "changed during named-risk checks")
				if riskReceipt(t, gh.issueBody).Name == "" || riskReceipt(t, gh.prBody).Name == "" {
					t.Fatal("fixture did not exercise an interrupted pre-attempt audit")
				}
			} else {
				gh.mergeOutOfBand()
			}
			before := gh.mutations
			ciExceptionInvoke(t, env, "merge", req, ExitError, "no prior recorded named review risk acceptance")
			ack := ciExceptionDecision(t, env, gh, "acknowledge-already-merged-pr")
			ciExceptionInvoke(t, env, "merge", run.MergeRequest{SchemaVersion: 1, IssueNumber: 1, MergedAcknowledgment: ack},
				ExitError, "acknowledgment cannot supply prior acceptance")
			out := ciExceptionInvoke(t, env, "resume", nil, ExitOK, "")
			if !bytes.Contains(out, []byte("merged without recorded prior named review risk acceptance")) ||
				ciExceptionState(t, env.RepoRoot).Run.Issues[0].Phase != state.PhaseBlocked {
				t.Fatalf("resume misclassified a merge without prior acceptance: %s", out)
			}
			ciExceptionInvoke(t, env, "merge", req, ExitError, "phase blocked")
			ciExceptionInvoke(t, env, "cleanup", run.CleanupRequest{SchemaVersion: 1, IssueNumber: 1, Statement: "cleanup-issue"}, ExitError, "phase blocked")
			if gh.mergeAttempts != 0 || gh.issueState != "OPEN" || gh.mutations != before {
				t.Fatal("observing an out-of-band merge performed unauthorized merge/closure")
			}
		})
	}
}

func TestNamedReviewRiskCLIDoesNotBypassOtherGates(t *testing.T) {
	env, gh := ciExceptionFixture(t)
	review := namedRiskReview(t, env, gh)
	bad := review
	bad.Verdict = "request-changes"
	ciExceptionInvoke(t, env, "review", bad, ExitError, "residual_risk requires an approving review")
	bad = review
	bad.Judgments = []run.CriterionJudgment{{Criterion: 1, Judgment: "unverified", Reason: "missing execution evidence"}}
	ciExceptionInvoke(t, env, "review", bad, ExitError, "approve")
	bad = review
	bad.Reviewer.Model = "not-the-routed-reviewer"
	ciExceptionInvoke(t, env, "review", bad, ExitError, "not the routed reviewer")
	bad = review
	bad.ResidualRisk = &state.ResidualRisk{Name: "Missing when, impact and recovery"}
	ciExceptionInvoke(t, env, "review", bad, ExitError, "bounded nonblank")
	bad = review
	bad.Verifications = []run.VerificationInput{{Name: "risk-acceptance-23", Result: "pass"}}
	ciExceptionInvoke(t, env, "review", bad, ExitError, "engine-owned")
	if gh.mutations != 2 {
		t.Fatal("invalid review changed the fixture's original no-risk audit")
	}
	gh.failMirror = true
	ciExceptionInvoke(t, env, "review", review, ExitError, "scripted partial mirror failure")
	ciExceptionInvoke(t, env, "merge-report", run.MergeReportRequest{SchemaVersion: 1, IssueNumber: 1}, ExitError, "fully recorded review")
	// Recover the ordinary audit history after the interrupted cycle, via
	// another exact-head routed review which mirrors the issue record.
	ciExceptionInvoke(t, env, "review", review, ExitOK, "")
	manual := ciExceptionDecision(t, env, gh, "accept-incomplete-ci")
	ciExceptionInvoke(t, env, "merge-report", run.MergeReportRequest{SchemaVersion: 1, IssueNumber: 1, CIException: manual}, ExitError, "manual CI cannot authorize")
	ciExceptionInvoke(t, env, "merge-report", run.MergeReportRequest{SchemaVersion: 1, IssueNumber: 1}, ExitError, "required CI is failing")
	gh.bucket = "pass"
	req := riskMergeRequest(t, riskMergeReport(t, env))
	r := riskReadiness(t, env)
	if r.MergeReport.Preview == nil || r.MergeReport.Preview.ResidualRisk == nil || !strings.Contains(r.Merge.ApprovalRequired, "accept-review-risk") {
		t.Fatalf("readiness omitted the conditional human gate: %+v", r.Merge)
	}
	before := gh.mutations
	wrong := req
	wrong.Approval.RiskAcceptance = &run.RiskAcceptance{RiskID: "another-risk", Statement: "accept-review-risk"}
	ciExceptionInvoke(t, env, "merge", wrong, ExitError, "current report's risk_id")
	wrong = req
	wrong.Approval.RiskAcceptance = &run.RiskAcceptance{RiskID: req.Approval.RiskAcceptance.RiskID, Statement: "approve-merge"}
	ciExceptionInvoke(t, env, "merge", wrong, ExitError, "current report's risk_id")
	wrong = req
	wrong.Approval.Statement = ""
	ciExceptionInvoke(t, env, "merge", wrong, ExitError, "approval statement")
	wrong.Approval.Statement, wrong.Approval.ApprovedBy = "grant-approve-merge", "grant:test"
	ciExceptionInvoke(t, env, "merge", wrong, ExitError, "autonomy grant cannot approve this: named review risk")
	wrong = req
	wrong.CIException = manual
	ciExceptionInvoke(t, env, "merge", wrong, ExitError, "manual CI cannot authorize")
	gh.bucket = "pending"
	ciExceptionInvoke(t, env, "merge", req, ExitError, "required CI is pending")
	if gh.mutations != before || riskReceipt(t, gh.issueBody).Name != "" || gh.mergeAttempts != 0 {
		t.Fatal("an invalid approval or ineligible CI produced an acceptance or a merge")
	}
	gh.bucket = "pass"
	ciExceptionInvoke(t, env, "block", run.BlockRequest{SchemaVersion: 2, IssueNumber: 1, Class: "human-decision", Detail: "Scope decision outstanding"}, ExitOK, "")
	ciExceptionInvoke(t, env, "merge", req, ExitError, "phase blocked")
	ciExceptionInvoke(t, env, "block", run.BlockRequest{SchemaVersion: 2, IssueNumber: 1, Class: "secret", Detail: "Synthetic run stop"}, ExitOK, "")
	ciExceptionInvoke(t, env, "merge", req, ExitError, "stopped")
	if riskReceipt(t, gh.issueBody).Name != "" || gh.mergeAttempts != 0 {
		t.Fatal("acceptance overrode an issue/run block")
	}
}

func TestNamedReviewRiskCLIInvalidatesOldDecision(t *testing.T) {
	for _, name := range []string{"same head fresh review", "new head", "integration repair"} {
		t.Run(name, func(t *testing.T) {
			env, gh := ciExceptionFixture(t)
			nameReviewRisk(t, env, gh)
			gh.bucket = "pass"
			var first run.MergeReportResult
			if name == "same head fresh review" {
				first = *riskReadiness(t, env).MergeReport.Preview
			} else {
				first = riskMergeReport(t, env)
				gh.failMerge = true
				ciExceptionInvoke(t, env, "merge", riskMergeRequest(t, first), ExitError, "GitHub branch protection refused merge")
				gh.failMerge = false
			}
			old := riskMergeRequest(t, first)
			review := namedRiskReview(t, env, gh)
			switch name {
			case "new head":
				issue := ciExceptionState(t, env.RepoRoot).Run.Issues[0]
				wt := filepath.Join(env.RepoRoot, filepath.FromSlash(issue.Worktree))
				mcpWrite(t, filepath.Join(wt, "feature.txt"), []byte("new implementation\n"))
				lookupTestGit(t, wt, "add", "feature.txt")
				lookupTestGit(t, wt, "commit", "-m", "Update fixture")
				gh.head = lookupTestGit(t, wt, "rev-parse", "HEAD")
				lookupTestGit(t, wt, "push", "origin", issue.Branch)
				ciExceptionInvoke(t, env, "merge", old, ExitError, "PR moved to head")
				if preview := riskReadiness(t, env).MergeReport.Preview; preview.ResidualRisk != nil {
					t.Fatal("preview attached an earlier risk to a different head")
				}
				ciExceptionInvoke(t, env, "resume", nil, ExitOK, "")
				review.ReviewedHeadOID = gh.head
			case "integration repair":
				ciExceptionInvoke(t, env, "repair", run.RepairRequest{SchemaVersion: 1, IssueNumber: 1,
					RunID: ciExceptionState(t, env.RepoRoot).Run.ID, RepairNumber: 1, ExpectedPhase: state.PhaseAwaitingMerge,
					ExpectedHeadOID: gh.head, AuthorizedBy: "fixture-owner", Reason: "Reconcile unchanged integration base", Statement: run.RepairStatement}, ExitOK, "")
				ciExceptionInvoke(t, env, "merge-report", run.MergeReportRequest{SchemaVersion: 1, IssueNumber: 1}, ExitError, "no approving review")
				review.RepairNumber = 1
				review.Verifications = []run.VerificationInput{{Name: "repair check", Result: "pass"}}
			}
			ciExceptionInvoke(t, env, "review", review, ExitOK, "")
			report := riskMergeReport(t, env)
			req := riskMergeRequest(t, report)
			if first.ResidualRisk.RiskID == report.ResidualRisk.RiskID {
				t.Fatal("a later review reused the old risk identity")
			}
			replayed := req
			replayed.Approval.RiskAcceptance = old.Approval.RiskAcceptance
			before := gh.mergeAttempts
			ciExceptionInvoke(t, env, "merge", replayed, ExitError, "current report's risk_id")
			if gh.mergeAttempts != before {
				t.Fatal("a prior acceptance authorized the new review")
			}
			ciExceptionInvoke(t, env, "merge", req, ExitOK, "")
		})
	}
}

func TestOrdinaryAdvisoryReviewCLIStillNeedsOnlyMergeApproval(t *testing.T) {
	env, gh := ciExceptionFixture(t)
	review := namedRiskReview(t, env, gh)
	review.Summary = "Advisory: monitor worker restarts after upgrades. All criteria satisfied."
	review.ResidualRisk = nil
	ciExceptionInvoke(t, env, "review", review, ExitOK, "")
	gh.noRequired = true
	out := ciExceptionInvoke(t, env, "merge-report", run.MergeReportRequest{SchemaVersion: 1, IssueNumber: 1}, ExitOK, "")
	if bytes.Contains(out, []byte("residual_risk")) || !bytes.Contains(out, []byte("no_ci_statement")) {
		t.Fatalf("no-risk report changed or hid absence of required CI: %s", out)
	}
	approval := run.MergeApproval{PRNumber: 10, HeadOID: gh.head, ApprovedBy: "fixture-owner", Statement: "approve-merge", ApprovedAt: time.Now().UTC()}
	req := run.MergeRequest{SchemaVersion: 1, IssueNumber: 1, Approval: approval}
	req.Approval.RiskAcceptance = &run.RiskAcceptance{RiskID: "not-in-report", Statement: "accept-review-risk"}
	ciExceptionInvoke(t, env, "merge", req, ExitError, "no current named review risk")
	req.Approval.RiskAcceptance = nil
	out = ciExceptionInvoke(t, env, "merge", req, ExitOK, "")
	if bytes.Contains(out, []byte("risk_acceptance")) || gh.mergeAttempts != 1 || gh.issueState != "CLOSED" {
		t.Fatalf("ordinary approval did not preserve ordinary merge: %s", out)
	}
	completeRiskFixture(t, env, gh)
}
