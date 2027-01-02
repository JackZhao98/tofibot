package app

import (
	"strings"
	"testing"
)

// A claimed change needs the tool result that made it.
func TestMessageToolRequiresASuccessfulCallBeforeClaimingAChange(t *testing.T) {
	if !strings.Contains(messageToolDescription, "returned success in this run") {
		t.Fatal("the say tool does not tie a claimed change to a successful tool call")
	}
}
