package run

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/kninetimmy/orch/internal/manifest"
)

func TestNamedRiskAuditSurvivesRotationAndIsEngineOwned(t *testing.T) {
	const name = "risk-acceptance-42"
	if err := rejectEngineOwnedNames([]manifest.Verification{{Name: name}}); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("caller supplied a numbered review-risk acceptance: %v", err)
	}
	receipt := manifest.Verification{Name: name, Result: RiskAcceptanceStatement,
		Detail: `{"approved_by":"owner","risk":"` + strings.Repeat("r", 12000) + `"}`, CommitOID: readinessHead}
	check := manifest.Verification{Name: "ordinary-test", Result: "pass", Detail: strings.Repeat("x", 20000)}
	m := baseManifest()
	m.Verifications = []manifest.Verification{check, receipt}
	prBody, err := upsertCapped("PR prose\n", prAuditManifest(m))
	if err != nil {
		t.Fatal(err)
	}
	prAudit, err := manifest.Parse(prBody)
	if err != nil || !slices.Equal(prAudit.Verifications, []manifest.Verification{check}) {
		t.Fatal("issue-only receipt was copied to the PR or consumed its body cap")
	}

	body, err := upsertCapped("prose\n", m)
	if err != nil {
		t.Fatal(err)
	}
	got, err := manifest.Parse(body)
	if err != nil || len(got.Verifications) != 2 || got.Verifications[0].Detail != "" || got.Verifications[1] != receipt {
		t.Fatalf("rotated body failed to retain the exact acceptance: %+v, %v", got.Verifications, err)
	}
	m.Verifications[1].Detail = strings.Repeat("x", bodyCapHeadroom)
	if _, err := upsertCapped("prose\n", m); !errors.Is(err, ErrBodyTooLarge) {
		t.Fatalf("oversized acceptance must fail closed, got %v", err)
	}
}
