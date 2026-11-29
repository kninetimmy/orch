package run

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/kninetimmy/orch/internal/ghops"
	"github.com/kninetimmy/orch/internal/gitops"
	"github.com/kninetimmy/orch/internal/manifest"
	"github.com/kninetimmy/orch/internal/metrics"
	"github.com/kninetimmy/orch/internal/state"
)

// PROpenSchemaVersion is the pr-open request/result schema this build
// accepts and emits.
const PROpenSchemaVersion = 1

// VerificationInput is one required-test evidence entry the executor
// supplies (PRD §15: completion requires targeted-test evidence). A
// missing At is stamped by the engine. Name must not collide with an
// engine-owned verification (required-ci, merge, abandoned,
// review-cycle-<n>, or acceptance-criterion-<n>) — those are reserved
// so the engine's own record can never be quietly overwritten or
// duplicated by a caller-supplied entry (rejectEngineOwnedNames).
//
// There is deliberately no commit-OID field: the commit an entry was
// gathered at is stamped by the engine from a head it read itself
// (stampCommitOID), so the record's answer to "which commit is this
// evidence about" is never a caller's assertion.
type VerificationInput struct {
	Name    string `json:"name"`
	Command string `json:"command,omitempty"`
	Result  string `json:"result"`
	Detail  string `json:"detail,omitempty"`
	At      string `json:"at,omitempty"`
}

// PROpenRequest opens the PR for a dispatched issue, carrying the
// executor's verification evidence.
type PROpenRequest struct {
	SchemaVersion int                 `json:"schema_version"`
	IssueNumber   int                 `json:"issue_number"`
	Verifications []VerificationInput `json:"verifications"`
	// Usage is adapter-reported model usage for this PR-open call
	// (PRD §21 "where available"); optional and best-effort.
	Usage *metrics.Usage `json:"usage,omitempty"`
}

// PROpenResult reports the opened PR.
type PROpenResult struct {
	SchemaVersion int    `json:"schema_version"`
	IssueNumber   int    `json:"issue_number"`
	PRNumber      int    `json:"pr_number"`
	PRURL         string `json:"pr_url"`
}

// PROpen opens a pull request for a dispatched issue (PRD §12 step 9).
// Preconditions: the worktree is clean, the branch is strictly ahead of
// origin/<default> (no empty PRs), and no open PR already exists for the
// branch (an orphan from a crashed run fails closed naming resume/abort).
// It pushes the branch, records the verification evidence in the issue
// and PR audit records, creates the PR, and moves the issue to pr-open /
// awaiting-review. The verification set is written (not appended) so a
// pre-CreatePR crash re-runs cleanly.
func PROpen(ctx context.Context, env Env, reqJSON []byte) (*PROpenResult, error) {
	var req PROpenRequest
	if err := decodeRequest(reqJSON, &req); err != nil {
		return nil, err
	}
	if req.SchemaVersion != PROpenSchemaVersion {
		return nil, fmt.Errorf("%w: schema_version %d is unsupported (this build supports %d)", ErrBadRequest, req.SchemaVersion, PROpenSchemaVersion)
	}
	if err := req.Usage.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadRequest, err)
	}
	verifications, err := buildVerifications(req.Verifications, env.nowStamp())
	if err != nil {
		return nil, err
	}
	if err := rejectEngineOwnedNames(verifications); err != nil {
		return nil, err
	}

	c, err := loadVerb(env, req.IssueNumber, []state.Phase{state.PhaseDispatched}, false)
	if err != nil {
		return nil, err
	}
	issue := c.issue()

	gh, err := openGitHub(ctx, env)
	if err != nil {
		return nil, err
	}
	repo, err := gh.Repo(ctx)
	if err != nil {
		return nil, err
	}
	git, err := gitops.Open(ctx, env.Runner, env.RepoRoot)
	if err != nil {
		return nil, err
	}
	worktree := c.worktreeAbs()
	if err := git.RequireClean(ctx, worktree); err != nil {
		return nil, err
	}
	ahead, err := git.CommitsAhead(ctx, worktree, "origin/"+repo.DefaultBranch, issue.Branch)
	if err != nil {
		return nil, err
	}
	if ahead == 0 {
		return nil, fmt.Errorf("branch %s has no commits beyond origin/%s; refusing to open an empty PR (PRD §16)", issue.Branch, repo.DefaultBranch)
	}
	existing, err := gh.PRForBranch(ctx, issue.Branch)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return nil, fmt.Errorf("%w: PR #%d for branch %s; run `orch abort` or `orch resume` to adopt it", ErrPRExists, existing.Number, issue.Branch)
	}

	// Push the branch, then record the verifications on the issue body
	// before creating the PR. Before #353 the manifest activation seeded
	// carried no verifications, so replacing the list was idempotent on
	// retry. Now a grant activation seeds a plan-approval entry: it is
	// kept, and everything else is replaced, which is still idempotent.
	if err := git.Push(ctx, worktree, "origin", issue.Branch); err != nil {
		return nil, err
	}
	// The evidence above was gathered against the commits just pushed, so
	// the branch head is the commit it speaks for. It is read here, after
	// the push, and not offered as a request field: the executor reports
	// what it ran, the engine says where. The PR cannot supply it — the
	// record is written to the issue body before CreatePR, so there is no
	// PR to read a head from yet.
	headOID, err := git.RevParse(ctx, issue.Branch)
	if err != nil {
		return nil, err
	}
	stampCommitOID(verifications, headOID)

	iss, m, err := readIssueManifest(ctx, gh, issue.Number)
	if err != nil {
		return nil, err
	}
	m.Verifications = append(planApprovals(m.Verifications), verifications...)
	issueBody, err := upsertCapped(iss.Body, m)
	if err != nil {
		return nil, err
	}
	if err := gh.SetIssueBody(ctx, issue.Number, issueBody); err != nil {
		return nil, err
	}
	prBody, err := upsertCapped(prProse(issue, c.st.Run.Plan.Digest), prAuditManifest(m))
	if err != nil {
		return nil, err
	}
	prNumber, prURL, err := gh.CreatePR(ctx, ghops.PRSpec{
		Head:  issue.Branch,
		Base:  repo.DefaultBranch,
		Title: issue.Title,
		Body:  prBody,
	})
	if err != nil {
		return nil, err
	}

	issue.PRNumber = prNumber
	issue.PRURL = prURL
	issue.Phase = state.PhasePROpen
	if err := c.save(); err != nil {
		return nil, wrapAfterMutation(err)
	}
	if err := gh.SetStatus(ctx, issue.Number, ghops.StatusAwaitingReview); err != nil {
		return nil, wrapAfterMutation(err)
	}
	if err := c.save(); err != nil {
		return nil, wrapAfterMutation(err)
	}

	if err := c.recordMetric(metrics.Event{
		Verb:        "pr-open",
		IssueNumber: issue.Number,
		PRNumber:    prNumber,
		Role:        string(issue.Decision.Role),
		Usage:       req.Usage,
	}); err != nil {
		return nil, err
	}

	return &PROpenResult{
		SchemaVersion: PROpenSchemaVersion,
		IssueNumber:   issue.Number,
		PRNumber:      prNumber,
		PRURL:         prURL,
	}, nil
}

// buildVerifications converts the supplied inputs into manifest
// verifications, requiring at least one (PRD §15: pr-open's completion
// evidence is mandatory), and otherwise defers to convertVerifications.
func buildVerifications(inputs []VerificationInput, stamp string) ([]manifest.Verification, error) {
	if len(inputs) == 0 {
		return nil, fmt.Errorf("%w: pr-open requires at least one verification (PRD §15: completion needs targeted-test evidence)", ErrBadRequest)
	}
	return convertVerifications(inputs, stamp)
}

// convertVerifications converts the supplied inputs into manifest
// verifications, stamping missing At with stamp and rejecting a Detail
// over verificationDetailCap Unicode code points. An empty inputs converts
// to a nil slice with no error, so callers for whom verifications are
// optional (review) can treat "none supplied" as valid.
//
// It leaves CommitOID unset: both callers run this while validating the
// request, before any GitHub or git read, so the head is not known yet.
// Each applies stampCommitOID once it has read one.
func convertVerifications(inputs []VerificationInput, stamp string) ([]manifest.Verification, error) {
	if len(inputs) == 0 {
		return nil, nil
	}
	out := make([]manifest.Verification, len(inputs))
	for i, in := range inputs {
		if in.Name == "" {
			return nil, fmt.Errorf("%w: verifications[%d] name is empty", ErrBadRequest, i)
		}
		if in.Result == "" {
			return nil, fmt.Errorf("%w: verifications[%d] result is empty", ErrBadRequest, i)
		}
		if length := utf8.RuneCountInString(in.Detail); length > verificationDetailCap {
			return nil, fmt.Errorf("%w: verification %q detail has %d Unicode code points; maximum is %d; split the evidence across separately named verifications", ErrBadRequest, in.Name, length, verificationDetailCap)
		}
		at := in.At
		if at == "" {
			at = stamp
		}
		out[i] = manifest.Verification{
			Name:    in.Name,
			Command: in.Command,
			Result:  in.Result,
			Detail:  in.Detail,
			At:      at,
		}
	}
	return out, nil
}

// prProse is the human-readable portion of a PR body: a one-line summary,
// the Closes link that closes the issue on merge (PRD §12 step 17), the
// plan digest, and a pointer to the audit record. The objective and
// acceptance criteria are not restated in the prose because the record
// upsertCapped appends below it carries them, on the PR exactly as on
// the issue (manifest schema 2).
func prProse(issue *state.Issue, digest string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Delivers issue #%d: %s\n\n", issue.Number, issue.Title)
	fmt.Fprintf(&b, "Closes #%d\n\n", issue.Number)
	fmt.Fprintf(&b, "**Plan digest:** `%s`\n\n", digest)
	b.WriteString("The approved objective and acceptance criteria are in the audit record below.\n")
	return b.String()
}
