package run

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kninetimmy/orch/internal/ghops"
	"github.com/kninetimmy/orch/internal/manifest"
	"github.com/kninetimmy/orch/internal/state"
)

const RiskAcceptanceStatement = "accept-review-risk"

const riskApprovalGuidance = "At the existing merge gate, obtain one explicit human acceptance of the report's named risk (" +
	RiskAcceptanceStatement + ") and approval (" + MergeApprovalStatement + ") of the same PR and full head. A grant or manual CI exception cannot authorize it."

const riskMergeRetryGuidance = "Preserve the recorded acceptance and inspect GitHub; retry only the exact recorded `orch run merge` request while the reviewed head is current."

// RiskAcceptance is the host's explicit assertion alongside human approval.
// The engine binds it to the report, not to a separate GitHub identity.
type RiskAcceptance struct {
	RiskID    string `json:"risk_id"`
	Statement string `json:"statement"`
}

var riskAcceptanceNamePattern = regexp.MustCompile(`^risk-acceptance-[0-9]+$`)

func riskAcceptanceName(issue *state.Issue) string {
	return fmt.Sprintf("risk-acceptance-%d", issue.ReviewCycles)
}

func bindReviewRisk(c *verbCtx, req ReviewRequest, cycle int, at time.Time) (*state.ReviewRisk, error) {
	risk := req.ResidualRisk
	if risk == nil {
		return nil, nil
	}
	if req.Verdict != VerdictApprove || !headOIDPattern.MatchString(req.ReviewedHeadOID) {
		return nil, fmt.Errorf("%w: residual_risk requires an approving review of a full PR head OID", ErrBadRequest)
	}
	for _, value := range []string{risk.Name, risk.When, risk.Impact, risk.Recovery} {
		if strings.TrimSpace(value) == "" || len([]rune(value)) > verificationDetailCap {
			return nil, fmt.Errorf("%w: residual_risk requires bounded nonblank name, when, impact and recovery", ErrBadRequest)
		}
	}
	issue := c.issue()
	id, err := contentDigest(struct {
		RunID, HeadOID                       string
		Issue, PR, ReviewCycle, RepairNumber int
		Risk                                 state.ResidualRisk
	}{c.st.Run.ID, req.ReviewedHeadOID, issue.Number, issue.PRNumber, cycle, req.RepairNumber, *risk})
	if err != nil {
		return nil, err
	}
	return &state.ReviewRisk{ResidualRisk: *risk, RiskID: id, ReviewedAt: at.Format(time.RFC3339Nano)}, nil
}

func checkRiskApproval(c *verbCtx, approval MergeApproval) error {
	risk, acceptance := c.issue().ReviewRisk, approval.RiskAcceptance
	if risk == nil {
		if acceptance == nil {
			return nil
		}
		return fmt.Errorf("%w: no current named review risk matches this acceptance", ErrMergeApproval)
	}
	if acceptance == nil || acceptance.Statement != RiskAcceptanceStatement || acceptance.RiskID != risk.RiskID {
		return fmt.Errorf("%w: named review risk requires explicit %q with the current report's risk_id", ErrMergeApproval, RiskAcceptanceStatement)
	}
	at, err := time.Parse(time.RFC3339Nano, risk.ReviewedAt)
	actor := strings.TrimSpace(approval.ApprovedBy)
	if err != nil || actor == "" || strings.HasPrefix(actor, grantApproverPrefix) ||
		!approval.ApprovedAt.After(at) || approval.ApprovedAt.After(c.env.now()) ||
		(latestRepair(c.issue()) == nil && approval.RepairNumber != 0) {
		return fmt.Errorf("%w: named review risk requires the actual human approver and decision time after this review, for the current repair generation", ErrMergeApproval)
	}
	return nil
}

// readRiskReview verifies the work and independent review, not just the verdict
// or the presence of an acceptance. It grants no exception to a block.
func readRiskReview(ctx context.Context, c *verbCtx, gh *ghops.GH, pr ghops.PR) (ghops.Issue, manifest.Manifest, error) {
	issue := c.issue()
	var iss ghops.Issue
	var m manifest.Manifest
	for _, b := range issue.Blocks {
		if b.Cause != state.BlockOperational && b.Resolution == nil {
			return iss, m, fmt.Errorf("%w: unresolved decision block %d requires its own resolution", ErrMergeApproval, b.ID)
		}
	}
	if err := checkDependencies(c.st.Run, issue); err != nil {
		return iss, m, err
	}
	if err := checkApprovedWork(issue); err != nil {
		return iss, m, err
	}
	if err := checkApprovingReview(issue); err != nil {
		return iss, m, err
	}
	repo, err := gh.Repo(ctx)
	if err != nil {
		return iss, m, err
	}
	if repo.URL == "" || repo.DefaultBranch == "" || pr.Number != issue.PRNumber || pr.URL != issue.PRURL ||
		pr.URL != repo.URL+"/pull/"+strconv.Itoa(issue.PRNumber) || pr.BaseRefName != repo.DefaultBranch ||
		pr.HeadRefName != issue.Branch || pr.HeadRefOid != issue.ReviewedHeadOID {
		return iss, m, fmt.Errorf("%w: registered PR identity, base, branch or reviewed head differs from the live PR", ErrReviewStale)
	}
	iss, m, err = readIssueManifest(ctx, gh, issue.Number)
	if err != nil {
		return iss, m, err
	}
	if iss.Number != issue.Number || iss.URL != issue.URL || iss.URL != repo.URL+"/issues/"+strconv.Itoa(issue.Number) ||
		(iss.State != "OPEN" && (iss.State != "CLOSED" || pr.State != "MERGED")) {
		return iss, m, fmt.Errorf("%w: named review risk does not identify the registered issue", ErrReviewStale)
	}
	if _, err := readinessReviewEvidence(issue, c.st.Run.Plan.ConfigRevision, m); err != nil {
		return iss, m, fmt.Errorf("%w: %v", ErrReviewStale, err)
	}
	return iss, m, nil
}

func checkRiskReviewMirror(pr ghops.PR, m manifest.Manifest, partial *manifest.Verification) error {
	mirror, err := manifest.Parse(pr.Body)
	if err != nil {
		return err
	}
	// An interrupted issue-first write may leave only this exact current
	// receipt missing from the PR. Historical receipts are still compared.
	if partial != nil && !slices.ContainsFunc(mirror.Verifications, func(v manifest.Verification) bool { return v.Name == partial.Name }) {
		m.Verifications = slices.DeleteFunc(slices.Clone(m.Verifications), func(v manifest.Verification) bool { return v.Name == partial.Name })
	}
	if !sameReadinessAudit(m, mirror) {
		return fmt.Errorf("%w: issue and PR audit records contradict each other", ErrReviewStale)
	}
	return nil
}

func confirmRiskPR(ctx context.Context, gh *ghops.GH, want ghops.PR) error {
	pr, err := gh.PR(ctx, want.Number)
	if err != nil {
		return err
	}
	if pr.Number != want.Number || pr.State != want.State || pr.HeadRefOid != want.HeadRefOid ||
		pr.URL != want.URL || pr.HeadRefName != want.HeadRefName || pr.BaseRefName != want.BaseRefName || pr.Body != want.Body {
		return fmt.Errorf("%w: PR #%d changed during named-risk checks; inspect the live PR before retrying", ErrReviewStale, want.Number)
	}
	return nil
}

type riskAcceptanceRecord struct {
	RunID    string           `json:"run_id"`
	Issue    int              `json:"issue_number"`
	PRURL    string           `json:"pr_url"`
	Approval MergeApproval    `json:"approval"`
	Risk     state.ReviewRisk `json:"risk"`
}

func riskAcceptanceReceipt(issue *state.Issue, m manifest.Manifest) (*manifest.Verification, error) {
	name := riskAcceptanceName(issue)
	var got *manifest.Verification
	for i := range m.Verifications {
		if m.Verifications[i].Name == name {
			if got != nil {
				return nil, fmt.Errorf("%w: duplicate audit entry %s", ErrMergeApproval, name)
			}
			got = &m.Verifications[i]
		}
	}
	return got, nil
}

func checkRecordedRiskAcceptance(issue *state.Issue, receipt *manifest.Verification) error {
	if issue.RiskAcceptanceDigest == "" || receipt == nil {
		return fmt.Errorf("%w: no prior recorded named review risk acceptance; a merged PR cannot supply one", ErrMergeApproval)
	}
	digest, err := contentDigest(*receipt)
	if err != nil {
		return err
	}
	if digest != issue.RiskAcceptanceDigest {
		return fmt.Errorf("%w: named review risk acceptance audit differs from the recorded decision", ErrMergeApproval)
	}
	return nil
}

// prepareRiskMerge permits an exact retry, never a new acceptance for a PR
// already observed merged. The local digest checkpoints the full remote
// receipt only after both durable audit writes and a subsequent OPEN read.
func prepareRiskMerge(ctx context.Context, c *verbCtx, gh *ghops.GH, pr ghops.PR, approval MergeApproval) (manifest.Manifest, error) {
	issue := c.issue()
	iss, m, err := readRiskReview(ctx, c, gh, pr)
	if err != nil {
		return m, err
	}
	if issue.Phase == state.PhaseMerged && iss.State != "CLOSED" {
		return m, fmt.Errorf("%w: issue #%d is not CLOSED after the recorded merge; investigate before cleanup", ErrMergeApproval, issue.Number)
	}
	approval.ApprovedAt = approval.ApprovedAt.UTC()
	detail, err := json.Marshal(riskAcceptanceRecord{c.st.Run.ID, issue.Number, pr.URL, approval, *issue.ReviewRisk})
	if err != nil {
		return m, err
	}
	receipt, err := riskAcceptanceReceipt(issue, m)
	if err != nil {
		return m, err
	}
	if receipt != nil && (receipt.Detail != string(detail) || receipt.Result != RiskAcceptanceStatement || receipt.CommitOID != pr.HeadRefOid) {
		return m, fmt.Errorf("%w: retry must carry the exact recorded named review risk acceptance and merge approval", ErrMergeApproval)
	}
	recorded := issue.RiskAcceptanceDigest != ""
	if recorded || pr.State == "MERGED" {
		if err := checkRecordedRiskAcceptance(issue, receipt); err != nil {
			return m, err
		}
	}
	if pr.State == "MERGED" {
		return m, nil
	}

	var partial *manifest.Verification
	if !recorded {
		partial = receipt
	}
	if err := checkRiskReviewMirror(pr, m, partial); err != nil {
		return m, err
	}
	summary, err := gh.RequiredCI(ctx, issue.PRNumber)
	if err != nil {
		return m, err
	}
	if err := requireMergeableCI(summary.State); err != nil {
		return m, err
	}
	if err := confirmRiskPR(ctx, gh, pr); err != nil {
		return m, err
	}
	if recorded {
		return m, nil
	}
	if err := gh.CheckDirectMerge(ctx, pr); err != nil {
		return m, err
	}

	if receipt == nil {
		receipt = &manifest.Verification{Name: riskAcceptanceName(issue), Result: RiskAcceptanceStatement,
			Detail: string(detail), CommitOID: pr.HeadRefOid, At: c.env.nowStamp()}
		m.Verifications = append(m.Verifications, *receipt)
	}
	digest, err := contentDigest(*receipt)
	if err != nil {
		return m, err
	}
	issueBody, err := upsertCapped(iss.Body, m)
	if err != nil {
		return m, err
	}
	prBody, err := upsertCapped(pr.Body, m)
	if err != nil {
		return m, err
	}
	if issueBody != iss.Body {
		if err := gh.SetIssueBody(ctx, issue.Number, issueBody); err != nil {
			return m, wrapAfterMutation(err)
		}
	}
	if prBody != pr.Body {
		if err := gh.SetPRBody(ctx, pr.Number, prBody); err != nil {
			return m, wrapAfterMutation(err)
		}
	}
	pr.Body = prBody
	if err := confirmRiskPR(ctx, gh, pr); err != nil {
		return m, wrapAfterMutation(err)
	}
	issue.RiskAcceptanceDigest = digest
	// This is durable before any direct submission. It cannot say whether
	// GitHub received or completed a request whose result was not observed.
	if err := c.save(); err != nil {
		return m, wrapAfterMutation(err)
	}
	return m, nil
}
