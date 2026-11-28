package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kninetimmy/orch/internal/manifest"
	"github.com/kninetimmy/orch/internal/run"
	"github.com/kninetimmy/orch/internal/state"
)

func TestNamedReviewRiskCLILostMergeResponsePreservesRepairPin(t *testing.T) {
	env, gh := ciExceptionFixture(t)
	nameReviewRisk(t, env, gh)
	gh.bucket = "pass"
	req := riskMergeRequest(t, riskMergeReport(t, env))
	gh.checkMergeAttempt = func() {
		issue := ciExceptionState(t, env.RepoRoot).Run.Issues[0]
		if issue.RiskAcceptanceDigest == "" || issue.ApprovedHeadOID != gh.head {
			t.Fatal("direct merge was submitted before its checkpoint was durable")
		}
	}
	gh.loseDirectResponse = true
	ciExceptionInvoke(t, env, "merge", req, ExitError, "scripted lost direct merge response")
	if gh.lostDirectHead != gh.head || gh.prState != "OPEN" || gh.queueEnabled || gh.queued || gh.autoMerge {
		t.Fatal("fixture did not receive the direct request while reporting an idle open PR")
	}
	path := filepath.Join(env.RepoRoot, state.Path)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	receipt, mutations := riskReceipt(t, gh.issueBody), gh.mutations
	repair := run.RepairRequest{SchemaVersion: 1, IssueNumber: 1, RunID: ciExceptionState(t, env.RepoRoot).Run.ID, RepairNumber: 1,
		ExpectedPhase: state.PhaseAwaitingMerge, ExpectedHeadOID: gh.head,
		AuthorizedBy: "fixture-owner", Reason: "Reconcile unchanged integration base", Statement: run.RepairStatement}
	ciExceptionInvoke(t, env, "repair", repair, ExitError, "named-risk merge checkpoint")
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) || gh.mutations != mutations || receipt.Name == "" {
		t.Fatalf("refused repair changed state or GitHub: %v", err)
	}
	t.Log("public merge lost its response; on an idle OPEN PR, public repair refused without changing the checkpoint or audit")
	if out := ciExceptionInvoke(t, env, "resume", nil, ExitOK, ""); !bytes.Contains(out, []byte("retry only the exact")) {
		t.Fatalf("resume did not explain how to recover the checkpoint: %s", out)
	}

	// The fixture now reports completion of the original request, without
	// invoking another merge or changing the authorized head.
	gh.mergeOutOfBand()
	out := ciExceptionInvoke(t, env, "merge", req, ExitOK, "")
	if gh.directMergeAttempts != 1 || gh.issueState != "CLOSED" ||
		ciExceptionState(t, env.RepoRoot).Run.Issues[0].Phase != state.PhaseMerged ||
		riskReceipt(t, gh.issueBody) != receipt || !bytes.Contains(out, []byte(receipt.Name)) {
		t.Fatalf("exact retry did not close the issue from the original merge and receipt: %s", out)
	}
	t.Log("original attempt became MERGED; exact public merge retry closed the issue without resubmission or a second receipt")
}

func namedRiskHistory(t *testing.T) (Env, *ciExceptionGitHub, run.ReviewRequest) {
	t.Helper()
	env, gh := ciExceptionFixture(t)
	nameReviewRisk(t, env, gh)
	gh.bucket = "pass"
	req := riskMergeRequest(t, riskMergeReport(t, env))
	// Both audit writes landed but no submission was checkpointed.
	gh.loseMirrorResponse = true
	ciExceptionInvoke(t, env, "merge", req, ExitError, "scripted lost audit mirror response")
	if receipt := riskReceipt(t, gh.issueBody); receipt.Name == "" || riskReceipt(t, gh.prBody) != receipt || gh.mergeAttempts != 0 {
		t.Fatal("fixture did not record both copies of the acceptance before submission")
	}
	ciExceptionInvoke(t, env, "repair", run.RepairRequest{SchemaVersion: 1, IssueNumber: 1, RunID: ciExceptionState(t, env.RepoRoot).Run.ID,
		RepairNumber: 1, ExpectedPhase: state.PhaseAwaitingMerge, ExpectedHeadOID: gh.head,
		AuthorizedBy: "fixture-owner", Reason: "Reconcile unchanged integration base", Statement: run.RepairStatement}, ExitOK, "")
	review := namedRiskReview(t, env, gh)
	review.RepairNumber = 1
	review.Verifications = []run.VerificationInput{{Name: "repair check", Result: "pass"}}
	ciExceptionInvoke(t, env, "review", review, ExitOK, "")
	return env, gh, review
}

func TestNamedReviewRiskCLIPollingPreservesHistoricalReceipts(t *testing.T) {
	env, gh, _ := namedRiskHistory(t)
	issueBody, prBody := gh.issueBody, gh.prBody
	ci := run.CIRequest{SchemaVersion: run.CISchemaVersion, IssueNumber: 1}
	for _, tc := range []struct {
		name, receipt   string
		onIssue, remove bool
	}{
		{"changed issue risk acceptance", "risk-acceptance-2", true, false},
		{"missing issue review evidence", "review-evidence-2", true, true},
		{"missing PR risk acceptance", "risk-acceptance-2", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gh.issueBody, gh.prBody = issueBody, prBody
			body := &gh.prBody
			if tc.onIssue {
				body = &gh.issueBody
			}
			editProtectedReceipt(t, body, tc.receipt, tc.remove)
			issue, mirror, mutations := gh.issueBody, gh.prBody, gh.mutations
			ciExceptionInvoke(t, env, "ci", ci, ExitError, "protected review receipts")
			if gh.mutations != mutations || gh.issueBody != issue || gh.prBody != mirror {
				t.Fatal("CI polling changed a body despite the protected receipt mismatch")
			}
		})
	}
	if t.Failed() {
		return
	}

	gh.issueBody, gh.prBody = issueBody, prBody
	gh.bucket, gh.failMirror = "pending", true
	ciExceptionInvoke(t, env, "ci", ci, ExitError, "scripted partial mirror failure")
	gh.bucket = "pass"
	ciExceptionInvoke(t, env, "ci", ci, ExitOK, "")
	var results []string
	var retained []manifest.Verification
	for _, v := range ciExceptionManifest(t, gh.prBody).Verifications {
		if v.Name == "required-ci" {
			results = append(results, v.Result)
		} else {
			retained = append(retained, v)
		}
	}
	if !slices.Equal(results, []string{"passing"}) || gh.issueBody != gh.prBody ||
		!slices.Equal(retained, ciExceptionManifest(t, prBody).Verifications) {
		t.Fatal("CI could not converge an ordinary required-ci update while retaining the original receipts")
	}
	t.Log("public ci refused one-sided historical receipt edits and omissions without writes; matching receipts allowed required-ci to converge")
}

func TestNamedReviewRiskCLIFreshReviewPreservesHistoricalReceipts(t *testing.T) {
	env, gh, review := namedRiskHistory(t)
	issueBody, prBody := gh.issueBody, gh.prBody
	editProtectedReceipt(t, &gh.prBody, "review-evidence-2", false)
	edited, mutations := gh.prBody, gh.mutations
	ciExceptionInvoke(t, env, "review", review, ExitError, "protected review receipts")
	if gh.mutations != mutations || gh.issueBody != issueBody || gh.prBody != edited {
		t.Fatal("fresh review overwrote an audit body with conflicting old evidence")
	}
	gh.prBody = prBody
	ciExceptionInvoke(t, env, "review", review, ExitOK, "")
	if report := riskMergeReport(t, env); report.ReviewCycles != 4 {
		t.Fatal("after restoration, a fresh review did not record the next valid cycle")
	}
	t.Log("public review refused conflicting historical evidence without body writes and recovered after the original evidence was restored")
}

func editProtectedReceipt(t *testing.T, body *string, name string, remove bool) {
	t.Helper()
	m := ciExceptionManifest(t, *body)
	n := slices.IndexFunc(m.Verifications, func(v manifest.Verification) bool { return v.Name == name })
	if n < 0 {
		t.Fatalf("fixture lacks protected receipt %s", name)
	}
	if remove {
		m.Verifications = slices.Delete(m.Verifications, n, n+1)
	} else {
		m.Verifications[n].Detail += " "
	}
	changed, err := manifest.Upsert(*body, m)
	if err != nil {
		t.Fatal(err)
	}
	*body = changed
}

func TestNamedReviewRiskCLIAuditRecoveryChecksHistoricalReceipts(t *testing.T) {
	env, gh, review := namedRiskHistory(t)
	gh.failMirror = true
	ciExceptionInvoke(t, env, "review", review, ExitError, "scripted partial mirror failure")
	issueBody, prBody := gh.issueBody, gh.prBody
	if issueBody == prBody || gh.mergeAttempts != 0 {
		t.Fatal("fixture failed to leave the latest issue review unmirrored")
	}
	mutations := gh.mutations
	ciExceptionInvoke(t, env, "ci", run.CIRequest{SchemaVersion: run.CISchemaVersion, IssueNumber: 1}, ExitError, "protected review receipts")
	if gh.mutations != mutations || gh.issueBody != issueBody || gh.prBody != prBody {
		t.Fatal("CI bypassed explicit interrupted-review recovery")
	}
	statePath := filepath.Join(env.RepoRoot, state.Path)
	before, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, receipt   string
		onIssue, remove bool
	}{
		{"changed PR review evidence", "review-evidence-2", false, false},
		{"missing issue review evidence", "review-evidence-2", true, true},
		{"changed issue risk acceptance", "risk-acceptance-2", true, false},
		{"missing PR risk acceptance", "risk-acceptance-2", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gh.issueBody, gh.prBody = issueBody, prBody
			body := &gh.prBody
			if tc.onIssue {
				body = &gh.issueBody
			}
			editProtectedReceipt(t, body, tc.receipt, tc.remove)
			issue, mirror, mutations := gh.issueBody, gh.prBody, gh.mutations
			ciExceptionInvoke(t, env, "review", review, ExitError, "audit records contradict each other during review recovery")
			after, err := os.ReadFile(statePath)
			if err != nil || !bytes.Equal(before, after) || gh.mutations != mutations || gh.issueBody != issue || gh.prBody != mirror {
				t.Fatalf("refused recovery changed state or either audit body: %v", err)
			}
		})
	}
	gh.issueBody, gh.prBody = issueBody, prBody
	ciExceptionInvoke(t, env, "review", review, ExitOK, "")
	report := riskMergeReport(t, env)
	if report.ReviewCycles != 5 || !strings.Contains(gh.prBody, "review-cycle-4") || gh.issueBody != gh.prBody {
		t.Fatal("a legitimate latest-cycle mirror delay was not recoverable")
	}
	t.Log("public review refused conflicting or missing older protected receipts; with history restored, it caught up the latest mirror and produced a merge report")
}
