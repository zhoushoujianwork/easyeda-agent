package app

import (
	"fmt"
	"strings"
)

// trackLockResultError turns a partially effective or geometry-damaging
// pcb.track.lock into a non-zero CLI result (#403). The connector keeps the
// envelope ok:true so the caller can inspect the per-primitive evidence, but a
// lock that was dropped or that changed a via/track dimension must never look
// like success: silent dimension rounding is exactly what #403 reported.
func trackLockResultError(action string, result map[string]any) error {
	if action != "pcb.track.lock" || result == nil {
		return nil
	}
	failures := anyStrings(asAnySlice(result["failures"]))
	changed := anyStrings(asAnySlice(result["geometryChanged"]))
	if len(failures) == 0 && len(changed) == 0 {
		return nil
	}
	var parts []string
	if len(failures) > 0 {
		parts = append(parts, fmt.Sprintf("%d lock write(s) failed: %s", len(failures), summarizeEvidence(failures)))
	}
	if len(changed) > 0 {
		parts = append(parts, fmt.Sprintf("%d primitive(s) changed geometry while locking: %s", len(changed), summarizeEvidence(changed)))
	}
	hint := "locked copper must keep its dimensions; preserve this response and the current document, restore any changed primitive from the pre-lock export, then retry with a connector/host that applies modify({primitiveLock}) without rewriting geometry"
	return fmt.Errorf("%s: %s; %s", action, strings.Join(parts, "; "), hint)
}

func summarizeEvidence(items []string) string {
	const max = 3
	if len(items) <= max {
		return strings.Join(items, "; ")
	}
	return strings.Join(items[:max], "; ") + fmt.Sprintf(" (+%d more)", len(items)-max)
}
