package run

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/kninetimmy/orch/internal/manifest"
)

func reviewAuditCycles(m manifest.Manifest, through int) (map[int]*manifest.Verification, error) {
	cycles := make(map[int]*manifest.Verification)
	for i := range m.Verifications {
		v := &m.Verifications[i]
		if !reviewCycleNamePattern.MatchString(v.Name) {
			continue
		}
		n, err := strconv.Atoi(strings.TrimPrefix(v.Name, "review-cycle-"))
		if err != nil || n <= 0 || n > through || v.Name != fmt.Sprintf("review-cycle-%d", n) {
			return nil, fmt.Errorf("audit review cycle %s contradicts the recorded cycle count %d", v.Name, through)
		}
		if cycles[n] != nil {
			return nil, fmt.Errorf("audit evidence is contradictory: duplicate %s", v.Name)
		}
		cycles[n] = v
	}
	return cycles, nil
}

// recoverReviewCycle is only for an explicitly pending latest reservation.
// If neither write took effect, reuse the empty slot. If the issue write
// took effect, keep that audit history even if the PR mirror is one cycle
// behind; the next actual review brings the mirror current.
func recoverReviewCycle(reserved int, issue manifest.Manifest, prBody string) (cycle int, mirrorLag bool, err error) {
	mirror, err := manifest.Parse(prBody)
	if err != nil {
		return 0, false, fmt.Errorf("cannot recover interrupted review with an invalid PR audit mirror: %w", err)
	}
	cycles, err := reviewAuditCycles(issue, reserved)
	if err != nil {
		return 0, false, err
	}
	mirrored, err := reviewAuditCycles(mirror, reserved)
	if err != nil {
		return 0, false, err
	}
	evidence := fmt.Sprintf("review-evidence-%d", reserved)
	for _, snapshot := range []struct {
		last         *manifest.Verification
		verification []manifest.Verification
	}{{cycles[reserved], issue.Verifications}, {mirrored[reserved], mirror.Verifications}} {
		if snapshot.last != nil {
			continue
		}
		for _, v := range snapshot.verification {
			if v.Name == evidence {
				return 0, false, fmt.Errorf("%w: %s exists without the reserved review cycle; investigate the audit history", ErrReviewStale, evidence)
			}
		}
	}
	for n := 1; n < reserved; n++ {
		if cycles[n] == nil || mirrored[n] == nil {
			return 0, false, fmt.Errorf("%w: interrupted review only permits reusing its last empty slot; earlier cycle %d is missing", ErrReviewStale, n)
		}
		a, b := *cycles[n], *mirrored[n]
		a.Detail, b.Detail = "", "" // ordinary prose can rotate independently
		if a != b {
			return 0, false, fmt.Errorf("%w: issue and PR disagree on earlier review cycle %d", ErrReviewStale, n)
		}
	}
	lag := cycles[reserved] != nil && mirrored[reserved] == nil
	if lag {
		// The latest issue-side review may append its own rows and replace
		// current checks, but it cannot change older protected history.
		issue = priorReviewAudit(issue, reserved)
		mirror = priorReviewAudit(mirror, reserved)
	}
	if !sameReadinessAudit(issue, mirror) {
		return 0, false, fmt.Errorf("%w: issue and PR audit records contradict each other during review recovery", ErrReviewStale)
	}
	if cycles[reserved] == nil {
		return reserved, false, nil
	}
	return reserved + 1, lag, nil
}

// priorReviewAudit keeps append-only review history, including any stray
// PR acceptance for the later comparison to reject. Ordinary verification
// and criterion snapshots can be replaced by the latest review.
func priorReviewAudit(m manifest.Manifest, interrupted int) manifest.Manifest {
	cycle := fmt.Sprintf("review-cycle-%d", interrupted)
	evidence := fmt.Sprintf("review-evidence-%d", interrupted)
	var history []manifest.Verification
	for _, v := range m.Verifications {
		if v.Name != cycle && v.Name != evidence && (reviewCycleNamePattern.MatchString(v.Name) ||
			reviewEvidenceNamePattern.MatchString(v.Name) || riskAcceptanceNamePattern.MatchString(v.Name)) {
			history = append(history, v)
		}
	}
	m.Verifications = history
	return m
}
