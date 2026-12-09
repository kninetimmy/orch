package run

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/kninetimmy/orch/internal/config"
	"github.com/kninetimmy/orch/internal/execx"
	"github.com/kninetimmy/orch/internal/execx/execxtest"
)

// Gate plan_digest values as builds before the fixes field computed them,
// taken from a scratch run of Plan on unmodified main (setupRepo with
// testConfigTOML), pinned as literals. Before contract v2 a plan listing no
// fixes had to stay digest-identical to preserve existing approvals. Now v2
// intentionally requires fresh approval; the contract-v1 projection must still
// match these literals, proving the absent fixes field itself changes nothing.
const (
	preFixesValidGateDigest    = "sha256:4ed88f5b107353974e9e18281322429df075f4ee69938f36c64b40b0821a4263"
	preFixesTwoIssueGateDigest = "sha256:d56dadabb150868bf8e93203029a220fc457bf7f0cf33c3fca5d957e46112e84"
)

// The v1 digest fixture must keep the inventory criterion that predated
// contract 6, not the material criterion used by the current gate.
const preMaterialBlastRadiusCriterion = "Blast radius (contributed by Orch because this issue declares a risk domain, not by the plan document): name every element of the structure this change touches and state, for each, whether the behavior it had before this change still holds; record a behavior this change removes as a before-and-after in the same document that stated the old behavior, rather than deleting that statement; and where a restriction is attributed to one named symbol, establish whether it holds for that symbol alone or for every symbol of its kind, and say which."

func TestGateDigestUnchangedForAPlanListingNoFixes(t *testing.T) {
	root := setupRepo(t, testConfigTOML)
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	for plan, want := range map[string]string{validPlanJSON(): preFixesValidGateDigest, twoIssuePlanJSON(): preFixesTwoIssueGateDigest} {
		doc, err := planInGateFixture(t, root, plan)
		if err != nil {
			t.Fatal(err)
		}
		legacy, err := effectiveContract(mustDecodePlan(t, plan), cfg, doc.Target)
		if err != nil {
			t.Fatal(err)
		}
		legacy.Execution.Version = 1
		legacy.Execution.BlastRadiusCriterion = preMaterialBlastRadiusCriterion
		for i, issue := range legacy.Plan.Issues {
			if len(issue.Facts.RiskDomains) > 0 {
				criteria := legacy.Issues[i].AcceptanceCriteria
				criteria[len(criteria)-1] = preMaterialBlastRadiusCriterion
			}
		}
		digest, err := contentDigest(struct {
			Plan      *PlanDoc        `json:"plan"`
			Execution ExecutionConfig `json:"execution"`
			Issues    []GateIssue     `json:"issues"`
		}{legacy.Plan, legacy.Execution, legacy.Issues})
		if err != nil {
			t.Fatal(err)
		}
		if digest != want {
			t.Errorf("contract-v1 plan_digest = %q, want the pre-fixes digest %q", digest, want)
		}
		if doc.PlanDigest == want {
			t.Error("current gate reused a contract-v1 approval digest")
		}
		gateJSON, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(gateJSON), "fixes") {
			t.Errorf("gate document for a plan listing no fixes mentions fixes:\n%s", gateJSON)
		}
	}
}

// fixesPlanJSON is validPlanJSON with its one issue fixing the given PRs.
func fixesPlanJSON(t *testing.T, fixes ...int) string {
	t.Helper()
	p := mustDecodePlan(t, validPlanJSON())
	p.Issues[0].Fixes = fixes
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestPlanGateShowsFixes(t *testing.T) {
	root := setupRepo(t, testConfigTOML)
	doc, err := planInGateFixture(t, root, fixesPlanJSON(t, 12, 7))
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if got := doc.Issues[0].Fixes; len(got) != 2 || got[0] != 12 || got[1] != 7 {
		t.Errorf("gate fixes = %v, want [12 7]", got)
	}
	ordinary, err := planInGateFixture(t, root, validPlanJSON())
	if err != nil {
		t.Fatal(err)
	}
	if doc.PlanDigest == ordinary.PlanDigest {
		t.Error("listing fixes left the plan_digest unchanged")
	}
}

// activateWithFixes scripts an activation of fixesPlanJSON(12) up to and
// including the fixes check, then the given tail.
func activateWithFixes(t *testing.T, root string, prCall execxtest.Call, tail ...execxtest.Call) (*execxtest.Script, error) {
	t.Helper()
	calls := append(activationTargetCalls(), prCall)
	calls = append(calls, tail...)
	script := &execxtest.Script{T: t, Calls: calls}
	env := Env{RepoRoot: root, Runner: muxRunner{git: execx.Local{}, gh: script}, Now: fixedNow}
	_, err := Activate(context.Background(), env, activationJSON(t, root, fixesPlanJSON(t, 12)))
	return script, err
}

func activationFixCall(state string) execxtest.Call {
	pr := "null"
	if state != "" {
		pr = fmt.Sprintf(`{"number":12,"state":%q}`, state)
	}
	return activationGraphQLCall("OrchActivationFix", fmt.Sprintf(`{"data":{"node":{"id":%q,"pullRequest":%s}}}`, activationRepoID, pr),
		func(t *testing.T, raw json.RawMessage) {
			checkGraphQLVariables(t, raw, map[string]any{"repositoryId": activationRepoID, "number": float64(12)})
		})
}

func TestActivateRecordsAndShowsMergedFixes(t *testing.T) {
	root := newActivateRepoWithConfig(t, metricsEnabledConfigTOML)
	tail := append([]execxtest.Call{ghLabelListEmptyCall()}, ghLabelCreateCalls()...)
	tail = append(tail, ghIssueCreateCall("Fix the status lock race", []string{"ready", "bug", "implementer", "standard"}, 1))
	script, err := activateWithFixes(t, root, activationFixCall("MERGED"), tail...)
	if err != nil {
		t.Fatalf("Activate: %v", err)
	}
	script.AssertExhausted()

	body := activationIssueBody(t, script, len(script.Calls)-1)
	if !strings.Contains(body, "**Fixes**\n\n- #12\n") {
		t.Errorf("issue body does not list the fixed PR:\n%s", body)
	}
	docs := loadMetricsDocs(t, root)
	if got := docs[0].Events[0].Fixes; len(got) != 1 || got[0] != 12 {
		t.Errorf("activate event fixes = %v, want [12]", got)
	}
}

func TestActivateIssueBodyOmitsFixesWhenNoneListed(t *testing.T) {
	if strings.Contains(issueBody(mustDecodePlan(t, validPlanJSON()).Issues[0], nil, "sha256:x"), "Fixes") {
		t.Error("issue body for an issue listing no fixes has a fixes entry")
	}
}

func TestActivateRefusesUnmergedOrMissingFixesBeforeCreatingAnything(t *testing.T) {
	wrongRepo := activationFixCall("MERGED")
	wrongRepo.Stdout = strings.Replace(wrongRepo.Stdout, activationRepoID, "R_other", 1)
	for name, call := range map[string]execxtest.Call{
		"open":                    activationFixCall("OPEN"),
		"closed":                  activationFixCall("CLOSED"),
		"missing":                 activationFixCall(""),
		"merged in a replacement": wrongRepo,
	} {
		t.Run(name, func(t *testing.T) {
			root := newActivateRepo(t)
			script, err := activateWithFixes(t, root, call)
			if !errors.Is(err, ErrFixesPRNotMerged) {
				t.Fatalf("err = %v, want ErrFixesPRNotMerged", err)
			}
			if !strings.Contains(err.Error(), "#12") {
				t.Errorf("err = %v, want it to name PR #12", err)
			}
			script.AssertExhausted()
			assertNoDeliveryState(t, root)
		})
	}
}
