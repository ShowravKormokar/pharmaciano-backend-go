package ai

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

func TestPackageCompiles(t *testing.T) {
	// Ensures the AI module package builds and vet passes.
	_ = NewService(nil, nil)
}

func TestReviewRecommendationRequiresReasonForRejection(t *testing.T) {
	svc := NewService(nil, nil)
	err := svc.ReviewRecommendation(
		context.Background(),
		uuid.New(),
		uuid.New(),
		uuid.New(),
		ReviewDecisionReject,
		"  ",
		1,
	)
	if err == nil {
		t.Fatal("expected rejection without a reason to fail validation")
	}
}
