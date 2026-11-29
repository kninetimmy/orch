package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kninetimmy/orch/internal/execx"
	"github.com/kninetimmy/orch/internal/lockfile"
	"github.com/kninetimmy/orch/internal/manifest"
	"github.com/kninetimmy/orch/internal/run"
	"github.com/kninetimmy/orch/internal/state"
)

const fixtureRisk = "A worker may need restart after an interrupted upgrade"

func (g *ciExceptionGitHub) mergeGraphQL(input io.Reader) (execx.Result, error) {
	g.t.Helper()
	var req struct {
		OperationName string
		Query         string
		Variables     map[string]any
	}
	if input == nil || json.NewDecoder(input).Decode(&req) != nil {
		g.t.Fatal("missing or malformed GitHub merge request")
	}
	switch req.OperationName {
	case "OrchPRMergeState":
		if req.Variables["owner"] != "o" || req.Variables["repo"] != "r" || req.Variables["number"] != float64(10) ||
			!strings.Contains(req.Query, "isMergeQueueEnabled") || !strings.Contains(req.Query, "isInMergeQueue") ||
			!strings.Contains(req.Query, "autoMergeRequest") {
			g.t.Fatalf("merge preflight did not ask about the registered PR and deferred merge state: %+v", req)
		}
		g.mergeProbes++
		if g.mergeProbes == g.queueOnMergeProbe {
			g.queueEnabled = true
		}
		var auto any
		if g.autoMerge {
			auto = map[string]string{"enabledAt": "2026-07-11T12:00:00Z"}
		}
		mergeState := g.directMergeState
		if mergeState == "" {
			mergeState = "CLEAN"
		}
		pr := map[string]any{"id": "PR_fixture", "number": 10, "url": "https://github.com/o/r/pull/10", "state": g.prState,
			"headRefName": g.branch, "headRefOid": g.head, "baseRefName": "main", "mergeStateStatus": mergeState,
			"isMergeQueueEnabled": g.queueEnabled, "isInMergeQueue": g.queued, "autoMergeRequest": auto}
		if g.omitMergeQueueField {
			delete(pr, "isInMergeQueue")
		}
		body, err := json.Marshal(map[string]any{"data": map[string]any{"repository": map[string]any{"pullRequest": pr}}})
		return execx.Result{Stdout: string(body)}, err
	case "OrchMergePRDirect":
		payload, _ := req.Variables["input"].(map[string]any)
		if len(payload) != 3 || payload["pullRequestId"] != "PR_fixture" || payload["expectedHeadOid"] != g.head ||
			payload["mergeMethod"] != "SQUASH" || !strings.Contains(req.Query, "mergePullRequest(input:") ||
			strings.Contains(req.Query, "enqueuePullRequest") || strings.Contains(req.Query, "enablePullRequestAutoMerge") {
			g.t.Fatalf("unexpected direct merge command: %+v", req)
		}
		if g.queueEnabled || g.queued || g.autoMerge {
			g.t.Fatal("direct merge submitted while a merge would defer or was already pending")
		}
		g.directMergeAttempts++
		g.mergeAttempts++
		if g.checkMergeAttempt != nil {
			g.checkMergeAttempt()
		}
		if g.failMerge {
			return execx.Result{ExitCode: 1, Stderr: "GitHub branch protection refused merge"}, nil
		}
		if g.loseDirectResponse {
			g.lostDirectHead = g.head
			return execx.Result{ExitCode: 1, Stderr: "scripted lost direct merge response"}, nil
		}
		if !g.directLeavesOpen {
			g.mergeOutOfBand()
		}
		g.mutations++
		// Independent PR view can contradict even an affirmative response.
		body, err := json.Marshal(map[string]any{"data": map[string]any{"mergePullRequest": map[string]any{
			"pullRequest": map[string]any{"id": "PR_fixture", "state": "MERGED", "headRefOid": g.head},
		}}})
		return execx.Result{Stdout: string(body)}, err
	default:
		g.t.Fatalf("unexpected GitHub GraphQL command: %s", req.OperationName)
		return execx.Result{}, nil
	}
}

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

func recordUncheckpointedRisk(t *testing.T, env Env, gh *ciExceptionGitHub, req run.MergeRequest) manifest.Verification {
	t.Helper()
	pr, mutations := gh.prBody, gh.mutations
	gh.loseIssueResponse = true
	ciExceptionInvoke(t, env, "merge", req, ExitError, "scripted lost issue audit response")
	receipt := riskReceipt(t, gh.issueBody)
	if receipt.Name == "" || gh.prBody != pr || gh.mutations != mutations+1 || gh.mergeAttempts != 0 ||
		ciExceptionState(t, env.RepoRoot).Run.Issues[0].RiskAcceptanceDigest != "" {
		t.Fatal("fixture did not leave only an issue receipt and no checkpoint or submission")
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

	prBody, originalIssueBody := gh.prBody, gh.issueBody
	gh.failIssueWrite = true
	ciExceptionInvoke(t, env, "merge", req, ExitError, "scripted first audit write failure")
	if gh.mutations != before || gh.issueBody != originalIssueBody || gh.prBody != prBody ||
		gh.mergeAttempts != 0 || ciExceptionState(t, env.RepoRoot).Run.Issues[0].RiskAcceptanceDigest != "" {
		t.Fatal("a failed first issue write created a receipt, checkpoint or submission")
	}
	receipt := recordUncheckpointedRisk(t, env, gh, req)
	issueBody := gh.issueBody
	before = gh.mutations
	for _, change := range []func(*run.MergeApproval){
		func(a *run.MergeApproval) { a.ApprovedBy = "different-fixture-owner" },
		func(a *run.MergeApproval) { a.ApprovedAt = a.ApprovedAt.Add(time.Nanosecond) },
	} {
		changed := req
		change(&changed.Approval)
		ciExceptionInvoke(t, env, "merge", changed, ExitError, "exact recorded named review risk acceptance")
	}
	if gh.mutations != before || gh.issueBody != issueBody || gh.prBody != prBody || gh.mergeAttempts != 0 {
		t.Fatal("a changed answer or decision time rewrote the issue receipt or attempted a merge")
	}
	editProtectedReceipt(t, &gh.prBody, "review-evidence-2", false)
	edited := gh.prBody
	ciExceptionInvoke(t, env, "merge", req, ExitError, "audit records contradict each other")
	if gh.mutations != before || gh.prBody != edited || gh.issueBody != issueBody || gh.mergeAttempts != 0 {
		t.Fatal("exact risk retry bypassed a conflicting protected review receipt")
	}
	gh.prBody = prBody
	gh.checkMergeAttempt = func() {
		issue := ciExceptionState(t, env.RepoRoot).Run.Issues[0]
		if receipt.CommitOID != gh.head || receipt.Result != "accept-review-risk" ||
			gh.issueBody != issueBody || gh.prBody != prBody || gh.mutations != before || issue.RiskAcceptanceDigest == "" {
			t.Fatal("a merge was attempted without the original issue receipt and checkpoint, or rewrote a body")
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
	t.Log("first issue write failed; exact retry recorded once despite a lost response, rejected changed approvals, then reused the issue receipt without a body write")

	changeObservation := func(m *manifest.Manifest) {
		for i := range m.Verifications {
			if m.Verifications[i] == receipt {
				m.Verifications[i].At = "2026-01-01T00:00:00Z"
			}
		}
	}
	editRiskFixtureAudit(t, &gh.issueBody, changeObservation)
	tampered := gh.issueBody
	ciExceptionInvoke(t, env, "merge", req, ExitError, "audit differs from the recorded decision")
	if gh.mergeAttempts != 1 || gh.mutations != before || gh.issueBody != tampered || gh.prBody != prBody {
		t.Fatal("changed checkpointed receipt permitted submission or was overwritten")
	}
	gh.issueBody = issueBody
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
	beforeClosure := gh.issueBody
	editRiskFixtureAudit(t, &gh.issueBody, changeObservation)
	tampered = gh.issueBody
	ciExceptionInvoke(t, env, "merge", req, ExitError, "audit differs from the recorded decision")
	if gh.issueState != "OPEN" || gh.mutations != before || gh.issueBody != tampered || gh.prBody != prBody {
		t.Fatal("changed checkpointed receipt permitted closure or was overwritten")
	}
	gh.issueBody = beforeClosure
	out := ciExceptionInvoke(t, env, "merge", req, ExitOK, "")
	if !bytes.Contains(out, []byte(receipt.Name)) || gh.mergeAttempts != 2 || gh.issueState != "CLOSED" {
		t.Fatalf("exact retry did not complete ordinary closure: %s", out)
	}
	before = gh.mutations
	ciExceptionInvoke(t, env, "merge", req, ExitOK, "")
	if gh.mergeAttempts != 2 || gh.directMergeAttempts != 2 || gh.mutations != before || riskReceipt(t, gh.issueBody) != receipt {
		t.Fatal("exact repeat after completion attempted a merge, mutated GitHub or duplicated the acceptance")
	}
	t.Log("changed checkpointed issue receipt blocked submission and closure; exact retry confirmed closure after the original receipt was restored")
	completeRiskFixture(t, env, gh)
}

func TestNamedReviewRiskCLIDoesNotSubmitDeferredMerge(t *testing.T) {
	env, gh := ciExceptionFixture(t)
	nameReviewRisk(t, env, gh)
	gh.bucket = "pass"
	req := riskMergeRequest(t, riskMergeReport(t, env))
	startMutations := gh.mutations
	for _, scenario := range []struct {
		queue, queued, auto bool
		state               string
		err                 string
	}{
		{queue: true, err: "requires a merge queue"},
		{queued: true, err: "already has a pending GitHub merge"},
		{auto: true, err: "already has a pending GitHub merge"},
		{state: "BLOCKED", err: "not eligible for an immediate non-admin merge"},
		{state: "UNKNOWN", err: "not eligible for an immediate non-admin merge"},
	} {
		gh.queueEnabled, gh.queued, gh.autoMerge = scenario.queue, scenario.queued, scenario.auto
		gh.directMergeState = scenario.state
		ciExceptionInvoke(t, env, "merge", req, ExitError, scenario.err)
	}
	if gh.mergeAttempts != 0 || gh.mutations != startMutations || riskReceipt(t, gh.issueBody).Name != "" {
		t.Fatal("refused deferred merge attempted submission or wrote a receipt")
	}
	gh.queueEnabled, gh.queued, gh.autoMerge = false, false, false
	gh.directMergeState = ""
	gh.omitMergeQueueField = true
	ciExceptionInvoke(t, env, "merge", req, ExitError, "pending GitHub merge state could not be verified")
	gh.omitMergeQueueField = false
	gh.queueOnMergeProbe = gh.mergeProbes + 2 // changes after the initial probe, before submission
	ciExceptionInvoke(t, env, "merge", req, ExitError, "requires a merge queue")
	if gh.mergeAttempts != 0 || gh.issueState != "OPEN" || !gh.queueEnabled {
		t.Fatal("the later queue restriction did not stop submission and closure")
	}
}

func TestNamedReviewRiskCLIRequiresPostCommandConfirmation(t *testing.T) {
	env, gh := ciExceptionFixture(t)
	nameReviewRisk(t, env, gh)
	gh.bucket = "pass"
	req := riskMergeRequest(t, riskMergeReport(t, env))
	gh.directLeavesOpen = true
	ciExceptionInvoke(t, env, "merge", req, ExitError, "expected MERGED at approved head")
	issue := ciExceptionState(t, env.RepoRoot).Run.Issues[0]
	if gh.directMergeAttempts != 1 || gh.issueState != "OPEN" || issue.Phase != state.PhaseAwaitingMerge ||
		riskReceipt(t, gh.issueBody).Name == "" {
		t.Fatal("the direct response alone completed the merge or lost its receipt")
	}
}

func TestNamedReviewRiskCLIPendingMergePreventsRepair(t *testing.T) {
	env, gh := ciExceptionFixture(t)
	nameReviewRisk(t, env, gh)
	gh.bucket = "pass"
	report := riskMergeReport(t, env)
	gh.failMerge = true
	ciExceptionInvoke(t, env, "merge", riskMergeRequest(t, report), ExitError, "GitHub branch protection refused merge")
	gh.failMerge = false
	st := ciExceptionState(t, env.RepoRoot)
	path := filepath.Join(env.RepoRoot, state.Path)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	repair := run.RepairRequest{SchemaVersion: 1, IssueNumber: 1, RunID: st.Run.ID, RepairNumber: 1, ExpectedPhase: state.PhaseAwaitingMerge,
		ExpectedHeadOID: gh.head, AuthorizedBy: "fixture-owner", Reason: "Reconcile unchanged integration base", Statement: run.RepairStatement}
	originalReceipt, mutations := riskReceipt(t, gh.issueBody), gh.mutations
	gh.autoMerge = true
	ciExceptionInvoke(t, env, "repair", repair, ExitError, "already has a pending GitHub merge")
	gh.autoMerge, gh.queued = false, true
	ciExceptionInvoke(t, env, "repair", repair, ExitError, "already has a pending GitHub merge")
	gh.queued, gh.omitMergeQueueField = false, true
	ciExceptionInvoke(t, env, "repair", repair, ExitError, "pending GitHub merge state could not be verified")
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) || gh.mutations != mutations ||
		gh.mergeAttempts != 1 || originalReceipt.Name == "" || riskReceipt(t, gh.issueBody) != originalReceipt {
		t.Fatalf("refused repair did not preserve the merge pin and prior acceptance: %v", err)
	}
}

func TestNamedReviewRiskCLIRecoversFirstAuditWriteFailure(t *testing.T) {
	env, gh := ciExceptionFixture(t)
	body, mirror := gh.issueBody, gh.prBody
	gh.failIssueWrite = true
	review := namedRiskReview(t, env, gh)
	ciExceptionInvoke(t, env, "review", review, ExitError, "scripted first audit write failure")
	if gh.issueBody != body || gh.prBody != mirror {
		t.Fatal("fixture failed to interrupt before either body write")
	}
	gh.bucket = "pass"
	ciExceptionInvoke(t, env, "merge-report", run.MergeReportRequest{SchemaVersion: 1, IssueNumber: 1}, ExitError, "fully recorded review")
	review.Summary = "Fresh independent review after the interrupted audit"
	m := ciExceptionManifest(t, body)
	m.Verifications = m.Verifications[:1] // keep the criterion, remove the older completed cycle
	gap, err := manifest.Upsert(body, m)
	if err != nil {
		t.Fatal(err)
	}
	gh.issueBody, gh.prBody = gap, gap
	before := gh.mutations
	ciExceptionInvoke(t, env, "review", review, ExitError, "earlier cycle 1 is missing")
	if gh.mutations != before || gh.issueBody != gap || gh.prBody != gap {
		t.Fatal("the retry tried to repair unverified older history")
	}
	gh.issueBody, gh.prBody = body, mirror
	ciExceptionInvoke(t, env, "review", review, ExitOK, "")
	report := riskMergeReport(t, env)
	if report.ReviewCycles != 2 || !strings.Contains(gh.issueBody, review.Summary) || gh.issueBody != gh.prBody {
		t.Fatalf("fresh review did not fill only the unused reservation: %+v", report)
	}
}

func TestNamedReviewRiskCLIRecoversConsecutiveAuditFailures(t *testing.T) {
	env, gh := ciExceptionFixture(t)
	review := namedRiskReview(t, env, gh)
	gh.failMirror = true
	ciExceptionInvoke(t, env, "review", review, ExitError, "scripted partial mirror failure")
	previous := gh.issueBody
	if previous == gh.prBody {
		t.Fatal("fixture did not leave the issue one cycle ahead")
	}
	gh.failIssueWrite = true
	ciExceptionInvoke(t, env, "review", review, ExitError, "scripted first audit write failure")
	if gh.issueBody != previous || gh.prBody != previous {
		t.Fatal("another interruption stranded the preceding issue-side review")
	}
	review.Summary = "Fresh routed review after both interruptions"
	ciExceptionInvoke(t, env, "review", review, ExitOK, "")
	gh.bucket = "pass"
	report := riskMergeReport(t, env)
	if report.ReviewCycles != 3 || gh.issueBody != gh.prBody || !strings.Contains(gh.issueBody, review.Summary) {
		t.Fatalf("review audit did not recover from consecutive failures: %+v", report)
	}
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
				// GitHub merges out of band after the issue write but
				// before the confirmation and checkpoint.
				prBody := gh.prBody
				gh.afterIssueWrite = gh.mergeOutOfBand
				ciExceptionInvoke(t, env, "merge", req, ExitError, "changed during named-risk checks")
				if riskReceipt(t, gh.issueBody).Name == "" || gh.prBody != prBody ||
					ciExceptionState(t, env.RepoRoot).Run.Issues[0].RiskAcceptanceDigest != "" {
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
	for _, name := range []string{"same head fresh review", "new head", "integration repair", "new head after checkpoint"} {
		t.Run(name, func(t *testing.T) {
			env, gh := ciExceptionFixture(t)
			nameReviewRisk(t, env, gh)
			gh.bucket = "pass"
			var first run.MergeReportResult
			var history manifest.Verification
			if name == "same head fresh review" {
				first = *riskReadiness(t, env).MergeReport.Preview
			} else {
				first = riskMergeReport(t, env)
				if name == "new head after checkpoint" {
					gh.failMerge = true
					ciExceptionInvoke(t, env, "merge", riskMergeRequest(t, first), ExitError, "GitHub branch protection refused merge")
					gh.failMerge = false
					history = riskReceipt(t, gh.issueBody)
				} else {
					history = recordUncheckpointedRisk(t, env, gh, riskMergeRequest(t, first))
				}
			}
			old := riskMergeRequest(t, first)
			review := namedRiskReview(t, env, gh)
			switch name {
			case "new head", "new head after checkpoint":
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
				if issue := ciExceptionState(t, env.RepoRoot).Run.Issues[0]; issue.Phase != state.PhaseInReview ||
					issue.ApprovedHeadOID != "" || issue.RiskAcceptanceDigest != "" || issue.ReviewRisk != nil {
					t.Fatal("resume did not invalidate the former head's authorization")
				}
				review.ReviewedHeadOID = gh.head
			case "integration repair":
				ciExceptionInvoke(t, env, "repair", run.RepairRequest{SchemaVersion: 1, IssueNumber: 1,
					RunID: ciExceptionState(t, env.RepoRoot).Run.ID, RepairNumber: 1, ExpectedPhase: state.PhaseAwaitingMerge,
					ExpectedHeadOID: gh.head, AuthorizedBy: "fixture-owner", Reason: "Reconcile unchanged integration base", Statement: run.RepairStatement}, ExitOK, "")
				ciExceptionInvoke(t, env, "merge-report", run.MergeReportRequest{SchemaVersion: 1, IssueNumber: 1}, ExitError, "no approving review")
				review.RepairNumber = 1
				review.Verifications = []run.VerificationInput{{Name: "repair check", Result: "pass"}}
			}
			if history.Name != "" {
				ciExceptionInvoke(t, env, "ci", run.CIRequest{SchemaVersion: run.CISchemaVersion, IssueNumber: 1}, ExitOK, "")
			}
			ciExceptionInvoke(t, env, "review", review, ExitOK, "")
			report := riskMergeReport(t, env)
			req := riskMergeRequest(t, report)
			if first.ResidualRisk.RiskID == report.ResidualRisk.RiskID {
				t.Fatal("a later review reused the old risk identity")
			}
			replayed := req
			replayed.Approval.RiskAcceptance = old.Approval.RiskAcceptance
			before, mutations := gh.mergeAttempts, gh.mutations
			ciExceptionInvoke(t, env, "merge", old, ExitError, "current report's risk_id")
			ciExceptionInvoke(t, env, "merge", replayed, ExitError, "current report's risk_id")
			if gh.mergeAttempts != before || gh.mutations != mutations {
				t.Fatal("a prior acceptance authorized the new review")
			}
			ciExceptionInvoke(t, env, "merge", req, ExitOK, "")
			if history.Name != "" {
				if !slices.Contains(ciExceptionManifest(t, gh.issueBody).Verifications, history) || riskReceipt(t, gh.prBody).Name != "" {
					t.Fatal("the stale decision was lost from the issue or copied to the PR")
				}
				t.Log("after a recorded issue receipt and stale authorization, CI, fresh review and merge report succeeded; only the new decision could merge")
			}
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
	if bytes.Contains(out, []byte("risk_acceptance")) || gh.mergeAttempts != 1 || gh.directMergeAttempts != 0 || gh.issueState != "CLOSED" {
		t.Fatalf("ordinary approval did not preserve ordinary merge: %s", out)
	}
	completeRiskFixture(t, env, gh)
}
