package notification

import (
	"testing"
)

func TestValidateActionURL(t *testing.T) {
	valid := []string{"/settings/system", "/inventory/items/123"}
	for _, value := range valid {
		if got, err := validateActionURL(value); err != nil || got != value {
			t.Fatalf("validateActionURL(%q) = %q, %v", value, got, err)
		}
	}
	invalid := []string{
		"https://example.com/path",
		"//example.com/path",
		"/../secret",
		"/settings\\system",
		"/javascript:alert(1)",
	}
	for _, value := range invalid {
		if _, err := validateActionURL(value); err == nil {
			t.Fatalf("validateActionURL(%q) unexpectedly succeeded", value)
		}
	}
}

func TestContainsControl(t *testing.T) {
	if !containsControl("safe\nunsafe") {
		t.Fatal("expected newline to be rejected")
	}
	if containsControl("safe text") {
		t.Fatal("ordinary text unexpectedly rejected")
	}
}
