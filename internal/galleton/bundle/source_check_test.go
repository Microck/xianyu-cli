//go:build !galleton_bundle

package bundle

import "testing"

// TestSourceBuildHasNoPayload pins the other half: a plain `go install` carries
// no engine, and says so instead of pretending.
func TestSourceBuildHasNoPayload(t *testing.T) {
	if len(Binary) != 0 {
		t.Fatal("the source build should not embed an engine")
	}
}
