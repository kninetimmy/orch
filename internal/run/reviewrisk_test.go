package run

import (
	"errors"
	"strings"
	"testing"

	"github.com/kninetimmy/orch/internal/manifest"
)

func TestNamedRiskAuditSurvivesRotationAndIsEngineOwned(t *testing.T) {
	const name = "risk-acceptance-42"
	if err := rejectEngineOwnedNames([]manifest.Verification{{Name: name}}); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("caller supplied a numbered review-risk acceptance: %v", err)
	}
	receipt := manifest.Verification{Name: name, Result: RiskAcceptanceStatement, Detail: `{"approved_by":"owner","risk":"recovery may need a restart"}`, CommitOID: readinessHead}
	m := baseManifest()
	m.Verifications = []manifest.Verification{
		{Name: "ordinary-test", Result: "pass", Detail: strings.Repeat("x", 30000)},
		receipt,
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
