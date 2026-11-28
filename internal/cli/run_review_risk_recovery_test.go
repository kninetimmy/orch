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

func TestNamedReviewRiskCLIConfirmsOriginalOpenPRBeforeCheckpoint(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*ciExceptionGitHub)
	}{
		{"moved head", func(g *ciExceptionGitHub) { g.head = strings.Repeat("e", 40) }},
		{"closed PR", func(g *ciExceptionGitHub) { g.prState = "CLOSED" }},
		{"edited PR body", func(g *ciExceptionGitHub) { g.prBody = "New PR prose\n\n" + g.prBody }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, gh := ciExceptionFixture(t)
			nameReviewRisk(t, env, gh)
			gh.bucket = "pass"
			req := riskMergeRequest(t, riskMergeReport(t, env))
			var actualPRBody string
			gh.afterIssueWrite = func() {
				tc.change(gh)
				actualPRBody = gh.prBody
			}
			before := gh.mutations
			ciExceptionInvoke(t, env, "merge", req, ExitError, "changed during named-risk checks")
			if gh.mutations != before+1 || gh.prBody != actualPRBody || gh.mergeAttempts != 0 ||
				ciExceptionState(t, env.RepoRoot).Run.Issues[0].RiskAcceptanceDigest != "" ||
				riskReceipt(t, gh.issueBody).CommitOID != req.Approval.HeadOID {
				t.Fatal("changed PR did not leave just the issue history and no submission or checkpoint")
			}
		})
	}
}

func TestNamedReviewRiskCLIRetriesFailedCheckpointSave(t *testing.T) {
	env, gh := ciExceptionFixture(t)
	nameReviewRisk(t, env, gh)
	gh.bucket = "pass"
	req := riskMergeRequest(t, riskMergeReport(t, env))
	prBody, before := gh.prBody, gh.mutations
	path := filepath.Join(env.RepoRoot, state.Path)
	backup := filepath.Join(t.TempDir(), "original-state.json")
	func() {
		// Block only the atomic replacement, after merge loaded valid state.
		var moved, blocked bool
		defer func() {
			if blocked {
				if err := os.Remove(path); err != nil {
					t.Error(err)
				}
			}
			if moved {
				if err := os.Rename(backup, path); err != nil {
					t.Fatal(err)
				}
			}
		}()
		gh.afterIssueWrite = func() {
			if err := os.Rename(path, backup); err != nil {
				t.Fatal(err)
			}
			moved = true
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
			blocked = true
		}
		ciExceptionInvoke(t, env, "merge", req, ExitError, "write "+state.Path)
	}()
	receipt := riskReceipt(t, gh.issueBody)
	if receipt.Name == "" || gh.prBody != prBody || gh.mutations != before+1 || gh.mergeAttempts != 0 ||
		ciExceptionState(t, env.RepoRoot).Run.Issues[0].RiskAcceptanceDigest != "" {
		t.Fatal("failed checkpoint did not leave the issue-only receipt without authority")
	}
	issueBody := gh.issueBody
	gh.checkMergeAttempt = func() {
		if gh.issueBody != issueBody || gh.prBody != prBody || gh.mutations != before+1 ||
			ciExceptionState(t, env.RepoRoot).Run.Issues[0].RiskAcceptanceDigest == "" {
			t.Fatal("retry rewrote a body or submitted before saving the checkpoint")
		}
	}
	ciExceptionInvoke(t, env, "merge", req, ExitOK, "")
	if gh.issueState != "CLOSED" || gh.directMergeAttempts != 1 || riskReceipt(t, gh.issueBody) != receipt {
		t.Fatal("exact retry did not close the issue with the original receipt")
	}
	t.Log("checkpoint save failed after the issue write; exact retry saved the checkpoint and closed without rewriting the receipt")
}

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
	recordUncheckpointedRisk(t, env, gh, req)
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
	receipt := riskReceipt(t, issueBody)
	ci := run.CIRequest{SchemaVersion: run.CISchemaVersion, IssueNumber: 1}
	for _, tc := range []struct {
		name, receipt   string
		onIssue, remove bool
	}{
		{"changed PR review evidence", "review-evidence-2", false, false},
		{"missing issue review evidence", "review-evidence-2", true, true},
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
	gh.issueBody, gh.prBody = issueBody, prBody
	if doc := riskReadiness(t, env); !doc.Review.Current || doc.MergeReport.Preview == nil || doc.MergeReport.Preview.ResidualRisk == nil {
		t.Fatal("issue-only receipt made the current mirrored review unverified")
	}
	editRiskFixtureAudit(t, &gh.prBody, func(m *manifest.Manifest) {
		m.Verifications = append(m.Verifications, receipt)
	})
	edited, mutations := gh.prBody, gh.mutations
	if doc := riskReadiness(t, env); doc.Review.Current || !strings.Contains(strings.Join(doc.Review.Requirements, "\n"), "audit records contradict") {
		t.Fatal("readiness hid a stray PR acceptance")
	}
	ciExceptionInvoke(t, env, "merge-report", run.MergeReportRequest{SchemaVersion: 1, IssueNumber: 1}, ExitError, "audit records contradict each other")
	ciExceptionInvoke(t, env, "ci", ci, ExitError, "protected review receipts")
	if gh.mutations != mutations || gh.issueBody != issueBody || gh.prBody != edited {
		t.Fatal("routine CI or merge inspection changed an audit with a stray PR acceptance")
	}

	gh.prBody = prBody
	gh.bucket, gh.failMirror = "pending", true
	ciExceptionInvoke(t, env, "ci", ci, ExitError, "scripted partial mirror failure")
	gh.bucket = "pass"
	ciExceptionInvoke(t, env, "ci", ci, ExitOK, "")
	var results []string
	var retained []manifest.Verification
	issueAudit := ciExceptionManifest(t, gh.issueBody)
	for _, v := range ciExceptionManifest(t, gh.prBody).Verifications {
		if v.Name == "required-ci" {
			if !slices.Contains(issueAudit.Verifications, v) {
				t.Fatal("required CI did not converge to the same record")
			}
			results = append(results, v.Result)
		} else {
			retained = append(retained, v)
		}
	}
	if !slices.Equal(results, []string{"passing"}) || riskReceipt(t, gh.issueBody) != receipt ||
		!slices.Equal(retained, ciExceptionManifest(t, prBody).Verifications) {
		t.Fatal("CI could not converge an ordinary required-ci update while retaining the original receipts")
	}
	t.Log("readiness, merge-report and CI refused a stray PR acceptance; dual review-evidence checks and ordinary CI convergence preserved issue-only history")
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

func TestNamedReviewRiskCLIManualCIConvergesWithHistoricalRisk(t *testing.T) {
	env, gh, review := namedRiskHistory(t)
	receipt := riskReceipt(t, gh.issueBody)
	review.ResidualRisk = nil
	ciExceptionInvoke(t, env, "review", review, ExitOK, "")
	gh.bucket = "cancel"
	approval := ciExceptionDecision(t, env, gh, run.CIExceptionStatement)
	approval.RepairNumber = review.RepairNumber
	req := run.MergeReportRequest{SchemaVersion: 1, IssueNumber: 1, CIException: approval}
	gh.failMirror = true
	ciExceptionInvoke(t, env, "merge-report", req, ExitError, "scripted partial mirror failure")
	out := ciExceptionInvoke(t, env, "merge-report", req, ExitOK, "")
	if !bytes.Contains(out, []byte("ci-exception-1")) || strings.Count(gh.prBody, "**ci-exception-1**") != 1 ||
		riskReceipt(t, gh.issueBody) != receipt || riskReceipt(t, gh.prBody).Name != "" {
		t.Fatalf("manual CI retry did not converge without copying old risk history: %s", out)
	}
}

func editProtectedReceipt(t *testing.T, body *string, name string, remove bool) {
	t.Helper()
	editRiskFixtureAudit(t, body, func(m *manifest.Manifest) {
		n := slices.IndexFunc(m.Verifications, func(v manifest.Verification) bool { return v.Name == name })
		if n < 0 {
			t.Fatalf("fixture lacks protected receipt %s", name)
		}
		if remove {
			m.Verifications = slices.Delete(m.Verifications, n, n+1)
		} else {
			m.Verifications[n].Detail += " "
		}
	})
}

func editRiskFixtureAudit(t *testing.T, body *string, edit func(*manifest.Manifest)) {
	t.Helper()
	m := ciExceptionManifest(t, *body)
	edit(&m)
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
	receipt := riskReceipt(t, issueBody)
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
		{"stray PR risk acceptance", receipt.Name, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gh.issueBody, gh.prBody = issueBody, prBody
			body := &gh.prBody
			if tc.onIssue {
				body = &gh.issueBody
			}
			if tc.receipt == receipt.Name {
				editRiskFixtureAudit(t, body, func(m *manifest.Manifest) {
					m.Verifications = append(m.Verifications, receipt)
				})
			} else {
				editProtectedReceipt(t, body, tc.receipt, tc.remove)
			}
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
	if report.ReviewCycles != 5 || !strings.Contains(gh.prBody, "review-cycle-4") ||
		riskReceipt(t, gh.prBody).Name != "" || riskReceipt(t, gh.issueBody) != receipt {
		t.Fatal("a legitimate latest-cycle mirror delay was not recoverable")
	}
	t.Log("public review refused conflicting or missing older evidence and a stray PR acceptance; recovery then caught up the mirror without copying issue-only history")
}
