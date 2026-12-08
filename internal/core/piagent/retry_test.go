package piagent

import "testing"

func TestPiCapacityError(t *testing.T) {
	for _, tc := range []struct {
		message string
		want    bool
	}{
		{"529 Selected model is at capacity. Please try a different model.", true},
		{"529 overloaded", true},
		{"529: unexpected provider response", true},
		{"Server overloaded; retry later", true},
		{"Server overloaded", true},
		{"400 Invalid request", false},
		{"Could not open file line 529", false},
	} {
		if got := capacityError(tc.message); got != tc.want {
			t.Errorf("capacityError(%q) = %t, want %t", tc.message, got, tc.want)
		}
	}
}

func TestPiProviderDiagnostic(t *testing.T) {
	wrapped := `400 {"error":{"message":"scripted model failure","type":"invalid_request_error"}}`
	if got := providerError(wrapped); got != "scripted model failure" {
		t.Fatalf("wrapped diagnostic = %q", got)
	}
	if got := providerError(`529: {"code":"server_error","message":"provider busy"}`); got != "provider busy" {
		t.Fatalf("Pi HTTP diagnostic = %q", got)
	}
	const original = "configuration unreadable"
	if got := providerError(original); got != original {
		t.Fatalf("plain diagnostic = %q", got)
	}
}
