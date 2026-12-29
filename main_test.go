package main

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestMissingCurl(t *testing.T) {
	if os.Getenv("CURLIE_TEST_MISSING_CURL") == "1" {
		os.Args = []string{"curlie", "--version"}
		main()
		return
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestMissingCurl$")
	cmd.Env = append(os.Environ(),
		"CURLIE_TEST_MISSING_CURL=1",
		"PATH="+t.TempDir(),
	)
	output, err := cmd.CombinedOutput()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("expected exit 1 when curl cannot start, got %v; output: %s", err, output)
	}
	if !strings.Contains(string(output), "curl") {
		t.Fatalf("expected a curl startup diagnostic, got %q", output)
	}
}
