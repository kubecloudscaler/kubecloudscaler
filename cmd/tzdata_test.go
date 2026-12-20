package main

import (
	"os/exec"
	"strings"
	"testing"
)

func TestControllerEmbedsIANATimezoneData(t *testing.T) {
	out, err := exec.CommandContext(t.Context(), "go", "list", "-deps", ".").CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "time/tzdata") {
		t.Fatal("controller binary must import time/tzdata so IANA zones load without host zoneinfo")
	}
}
