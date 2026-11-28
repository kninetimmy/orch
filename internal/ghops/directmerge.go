package ghops

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

const prMergeStateQuery = `query OrchPRMergeState($owner: String!, $repo: String!, $number: Int!) {
  repository(owner: $owner, name: $repo) {
    pullRequest(number: $number) {
      id number url state headRefName headRefOid baseRefName mergeStateStatus
      isMergeQueueEnabled isInMergeQueue autoMergeRequest { enabledAt }
    }
  }
}`

type prMergeState struct {
	ID, URL, State                       string
	HeadRefName, HeadRefOid, BaseRefName string
	MergeStateStatus                     string
	Number                               int
	IsMergeQueueEnabled, IsInMergeQueue  *bool
	AutoMergeRequest                     json.RawMessage
}

// readPRMergeState proves a fresh view of the same open PR, not the checkout's
// current branch or a guessed default for unsupported GraphQL fields.
func (g *GH) readPRMergeState(ctx context.Context, pr PR) (string, prMergeState, error) {
	u := repositoryURL(pr.URL)
	if u == nil || u.Scheme != "https" || u.User != nil || pr.Number <= 0 ||
		pr.State != "OPEN" || pr.HeadRefName == "" || pr.HeadRefOid == "" || pr.BaseRefName == "" {
		return "", prMergeState{}, fmt.Errorf("cannot inspect pending merge for unverified open PR #%d", pr.Number)
	}
	slug, ok := strings.CutSuffix(strings.TrimPrefix(u.Path, "/"), "/pull/"+strconv.Itoa(pr.Number))
	host, owner, repo := repositorySelector(u.Host, slug)
	if !ok || host == "" {
		return "", prMergeState{}, fmt.Errorf("cannot inspect pending merge for PR #%d with an invalid repository identity", pr.Number)
	}
	var data struct {
		Repository struct{ PullRequest prMergeState }
	}
	err := g.graphql(ctx, host, "OrchPRMergeState", prMergeStateQuery,
		map[string]any{"owner": owner, "repo": repo, "number": pr.Number}, &data)
	if err != nil {
		return "", prMergeState{}, err
	}
	got := data.Repository.PullRequest
	if got.Number != pr.Number || got.URL != pr.URL || got.State != "OPEN" ||
		got.HeadRefName != pr.HeadRefName || got.HeadRefOid != pr.HeadRefOid || got.BaseRefName != pr.BaseRefName ||
		!githubNodeID.MatchString(got.ID) ||
		got.IsMergeQueueEnabled == nil || got.IsInMergeQueue == nil || len(got.AutoMergeRequest) == 0 {
		return "", prMergeState{}, fmt.Errorf("PR #%d changed or its open head, base or pending GitHub merge state could not be verified", pr.Number)
	}
	if *got.IsInMergeQueue || string(got.AutoMergeRequest) != "null" {
		return "", prMergeState{}, fmt.Errorf("PR #%d already has a pending GitHub merge (merge queue or auto-merge); preserve its authorization and re-inspect", pr.Number)
	}
	return host, got, nil
}

// CheckNoPendingMerge is used before repairing any pinned open PR. An
// enabled queue alone does not mean this PR has an operation outstanding.
func (g *GH) CheckNoPendingMerge(ctx context.Context, pr PR) error {
	_, _, err := g.readPRMergeState(ctx, pr)
	return err
}

func (g *GH) directMergeTarget(ctx context.Context, pr PR) (host, id string, err error) {
	host, got, err := g.readPRMergeState(ctx, pr)
	if err != nil {
		return "", "", err
	}
	if *got.IsMergeQueueEnabled {
		return "", "", fmt.Errorf("PR #%d targets a branch that requires a merge queue; named-risk acceptance permits a direct merge only", pr.Number)
	}
	// The direct primitive is also used by gh pr merge --admin. Keep the
	// non-admin eligibility preflight instead of relying on actor privileges.
	switch got.MergeStateStatus {
	case "CLEAN", "HAS_HOOKS", "UNSTABLE":
	default:
		return "", "", fmt.Errorf("PR #%d is not eligible for an immediate non-admin merge (GitHub merge state %q)", pr.Number, got.MergeStateStatus)
	}
	return host, got.ID, nil
}

// CheckDirectMerge screens a new named-risk decision before its audit writes.
// MergePRDirect repeats the same probe just before sending the mutation.
func (g *GH) CheckDirectMerge(ctx context.Context, pr PR) error {
	_, _, err := g.directMergeTarget(ctx, pr)
	return err
}

const directMergeMutation = `mutation OrchMergePRDirect($input: MergePullRequestInput!) {
  mergePullRequest(input: $input) { pullRequest { id state headRefOid } }
}`

// MergePRDirect submits only GitHub's immediate, expected-head mutation.
// It cannot request auto-merge, enqueue or administrative bypass. The run
// still independently reads the result before closing the issue.
func (g *GH) MergePRDirect(ctx context.Context, pr PR, strategy string, c Confirmation) error {
	if !c.ok {
		return fmt.Errorf("%w: merge PR #%d", ErrNotConfirmed, pr.Number)
	}
	if length := len(pr.HeadRefOid); length != 40 && length != 64 {
		return fmt.Errorf("direct merge of PR #%d requires a full approved head OID", pr.Number)
	}
	if _, err := hex.DecodeString(pr.HeadRefOid); err != nil {
		return fmt.Errorf("direct merge of PR #%d requires a full approved head OID", pr.Number)
	}
	method := map[string]string{"merge-commit": "MERGE", "squash": "SQUASH", "rebase": "REBASE"}[strategy]
	if method == "" {
		return fmt.Errorf("unknown merge strategy %q (want squash, rebase, or merge-commit)", strategy)
	}
	host, id, err := g.directMergeTarget(ctx, pr)
	if err != nil {
		return err
	}
	var data struct {
		MergePullRequest struct {
			PullRequest struct{ ID, State, HeadRefOid string }
		}
	}
	err = g.graphql(ctx, host, "OrchMergePRDirect", directMergeMutation, map[string]any{
		"input": map[string]string{"pullRequestId": id, "expectedHeadOid": pr.HeadRefOid, "mergeMethod": method},
	}, &data)
	if err != nil {
		return err
	}
	got := data.MergePullRequest.PullRequest
	if got.ID != id || got.State != "MERGED" || got.HeadRefOid != pr.HeadRefOid {
		return fmt.Errorf("direct merge of PR #%d did not return MERGED at the approved head; inspect GitHub before retrying", pr.Number)
	}
	return nil
}
