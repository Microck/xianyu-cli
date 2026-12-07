//go:build galleton_bundle

package bundle

import "testing"

// TestBundledPayloadIsEmbedded is the check the Makefile target depends on: a
// tagged build must carry the compiled engine, or the release binary silently
// needs a Go toolchain at runtime.
func TestBundledPayloadIsEmbedded(t *testing.T) {
	if len(Binary) == 0 {
		t.Fatal("the tagged build has no embedded engine")
	}
}
