package ai

import "testing"

func TestPackageCompiles(t *testing.T) {
	// Ensures the AI module package builds and vet passes.
	_ = NewService(nil, nil)
}
