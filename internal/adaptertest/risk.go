package adaptertest

import (
	"strings"
	"testing"

	"github.com/kninetimmy/orch/internal/run"
)

const materialReviewGrounds = "an unmet approved requirement, a failing required check, a materially false assurance, a weakened security boundary, or a credible risk of serious loss"
const materialRiskEvidence = "the concrete trigger in the supported environment, who or what is affected, plausible impact and recoverability"

// CheckProportionateRiskGuidance checks the planning, execution and verdict
// instructions shared by all hosts, not how a model follows them. Existing
// review checks still pin criterion judgments, required-test/security grounds
// and the evidence protocol.
func CheckProportionateRiskGuidance(t *testing.T, agentExtension string) {
	t.Helper()
	architect := "skills/orch-architect/SKILL.md"
	delivery := "skills/orch-delivery/SKILL.md"
	checkPhrases(t, "planning blocker bar", []string{
		"concrete trigger, who or what is affected, plausible impact and recoverability",
		"possibility alone is not a blocker",
		"a credible rare path to serious loss can justify stopping",
		"Reopen an accepted or materially addressed tradeoff only with new evidence that changes the assessment",
	}, []string{architect, delivery})
	checkPhrases(t, "Architect review risk guidance", []string{
		"With approved criteria and required checks satisfied and security rules intact, carry advisory residual risk forward without expanding scope or another fix cycle",
		"your risk judgment never replaces the reviewer's verdict",
	}, []string{architect})
	checkPhrases(t, "Delivery review risk guidance", []string{
		materialReviewGrounds,
		materialRiskEvidence,
		"Safe retries and unsupported configurations are advisory unless a blocking ground applies",
		"Carry advisories forward without expanding scope or another fix cycle",
		"Preserve the independent reviewer's verdict and judgments",
		"ask that reviewer rather than silently rewriting its verdict",
		"reviewer uncertainty that could change the approved outcome",
		"Before another fix dispatch, get the smallest relevant evidence if a material trigger is uncertain",
		"Ask the human for a scope decision before adding support for a new environment; re-plan and seek fresh approval if scope changes",
		"A record-only correction needs no implementation pass: have a fresh routed reviewer check the corrected PR prose or caller evidence at the unchanged live head",
		"Record the new review normally; required checks and authorization gates still apply",
	}, []string{delivery})

	checkPhrases(t, "executor risk guidance", []string{
		"Report residual risk without expanding scope for advisory edge cases",
		"If a material risk changes the approved outcome, pause and escalate it to the Architect",
		"concrete trigger, plausible impact and recoverability",
	}, []string{
		"agents/orch-implementer" + agentExtension,
		"agents/orch-specialist" + agentExtension,
	})

	for _, stem := range []string{"orch-reviewer", "orch-reviewer-safe"} {
		path := "agents/" + stem + agentExtension
		CheckReviewerRiskGuidance(t, path, readFile(t, path))
	}
}

// CheckReviewerRiskGuidance checks the same instructions in source and newly
// rendered definitions. The examples calibrate the written verdict rule;
// this check does not observe a model decide a verdict.
func CheckReviewerRiskGuidance(t *testing.T, name, text string) {
	t.Helper()
	content := normalizeWhitespace(text)
	for _, phrase := range []string{
		run.BlastRadiusCriterion,
		blastRadiusEvidence,
		"this stage is about coverage, not filtering",
		"Report low-severity findings and anything you are uncertain about",
		"Give each finding a severity and a confidence",
		"Decide the verdict after the findings are listed, as a separate judgment",
		materialReviewGrounds,
		materialRiskEvidence,
		"possibility alone is not a blocker",
		"A safe retry or an unsupported configuration is advisory unless a blocking ground applies",
		"Falsely acknowledging a human decision blocks",
		"An unusual overlap that stops safely and only requires re-planning is advisory absent a recovery promise or another blocking ground",
		"An ordinary paste that silently saves the wrong duration blocks",
		"A credible rare race that can delete the user's only copy of data is a verdict ground even if tests pass",
		"A stale display with no loss and an easy retry is advisory when no blocking ground applies",
		"Report nits, preferences and other advisory findings without requiring code changes or another review cycle",
		"Reopen an accepted or materially addressed tradeoff only with new evidence that changes the assessment",
		"Acceptance criteria, required checks, security rules and independent review remain mandatory",
	} {
		if !strings.Contains(content, normalizeWhitespace(phrase)) {
			t.Errorf("%s does not contain review risk guidance %q", name, phrase)
		}
	}
}
