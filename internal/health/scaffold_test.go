package health

import (
	"testing"

	"pgregory.net/rapid"
)

// TestScaffoldRapidAvailable anchors the pgregory.net/rapid property-based
// testing dependency and confirms the toolchain can run a rapid check. Real
// property tests are added by subsequent tasks.
func TestScaffoldRapidAvailable(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(0, 100).Draw(t, "n")
		if n < 0 || n > 100 {
			t.Fatalf("generator out of range: %d", n)
		}
	})
}
