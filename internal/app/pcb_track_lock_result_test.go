package app

import (
	"strings"
	"testing"
)

func TestTrackLockResultError(t *testing.T) {
	if err := trackLockResultError("pcb.track.lock", nil); err != nil {
		t.Fatalf("nil result: %v", err)
	}
	if err := trackLockResultError("pcb.via.list", map[string]any{"failures": []any{"x"}}); err != nil {
		t.Fatalf("other action: %v", err)
	}
	if err := trackLockResultError("pcb.track.lock", map[string]any{
		"failures": []any{}, "geometryChanged": []any{}, "verified": true,
	}); err != nil {
		t.Fatalf("clean result: %v", err)
	}

	err := trackLockResultError("pcb.track.lock", map[string]any{
		"failures": []any{"vias v1: host did not apply the lock write"},
	})
	if err == nil || !strings.Contains(err.Error(), "1 lock write(s) failed") || !strings.Contains(err.Error(), "modify({primitiveLock})") {
		t.Fatalf("failures error = %v", err)
	}

	err = trackLockResultError("pcb.track.lock", map[string]any{
		"geometryChanged": []any{"vias v1: holeDiameter 12.01 → 12", "vias v2: diameter 24.02 → 24"},
	})
	if err == nil || !strings.Contains(err.Error(), "2 primitive(s) changed geometry") ||
		!strings.Contains(err.Error(), "restore any changed primitive") {
		t.Fatalf("geometry error = %v", err)
	}

	err = trackLockResultError("pcb.track.lock", map[string]any{
		"failures":        []any{"a", "b", "c", "d"},
		"geometryChanged": []any{"e"},
	})
	if err == nil || !strings.Contains(err.Error(), "(+1 more)") {
		t.Fatalf("summarized error = %v", err)
	}
}
