package id

import (
	"strings"
	"testing"
)

func TestNew(t *testing.T) {
	first, err := New("nst")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	second, err := New("nst")
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if !strings.HasPrefix(first, "nst_") {
		t.Errorf("id = %q, want nst_ prefix", first)
	}
	if len(first) != len("nst_")+26 {
		t.Errorf("id length = %d, want %d", len(first), len("nst_")+26)
	}
	if first == second {
		t.Errorf("generated duplicate ids: %q", first)
	}
}

func TestNewRejectsInvalidPrefix(t *testing.T) {
	for _, prefix := range []string{"", "nst_id", "nst id"} {
		if _, err := New(prefix); err == nil {
			t.Errorf("New(%q) succeeded, want error", prefix)
		}
	}
}
