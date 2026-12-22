package args

import (
	"bytes"
	"os"
	"os/exec"
	"testing"
)

// TestNormalizeURLNoOutput checks that normalizeURL never writes to stdout or
// stderr, which are reserved for curl's output.
func TestNormalizeURLNoOutput(t *testing.T) {
	if u := os.Getenv("CURLIE_TEST_NORMALIZE_URL"); u != "" {
		normalizeURL(u)
		return
	}
	for _, u := range []string{"example.com/x", "http://exa%zzmple.com"} {
		var stdout, stderr bytes.Buffer
		cmd := exec.Command(os.Args[0], "-test.run=^TestNormalizeURLNoOutput$")
		cmd.Env = append(os.Environ(), "CURLIE_TEST_NORMALIZE_URL="+u)
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("%s: %v", u, err)
		}
		// The test binary prints PASS on stdout, anything else is stray output.
		if got := stdout.String(); got != "PASS\n" {
			t.Errorf("%s: unexpected stdout %q", u, got)
		}
		if got := stderr.String(); got != "" {
			t.Errorf("%s: unexpected stderr %q", u, got)
		}
	}
}
