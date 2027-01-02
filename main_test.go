package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rs/curlie/args"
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

func TestDefaultMethodForName(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts args.Opts
		want args.Opts
	}{
		{"post", nil, args.Opts{"-X", "POST"}},
		{filepath.Join("bin", "put"), nil, args.Opts{"-X", "PUT"}},
		{filepath.Join("bin", "delete.exe"), nil, args.Opts{"-X", "DELETE"}},
		{filepath.Join("bin", "head"), nil, args.Opts{"-I"}},
		{"head", args.Opts{"--request", "GET"}, args.Opts{"--request", "GET"}},
		{"post", args.Opts{"-I"}, args.Opts{"-I"}},
		{"delete", args.Opts{"-X", "PUT"}, args.Opts{"-X", "PUT"}},
		{"curlie", nil, nil},
	} {
		if got := defaultMethodForName(tc.name, tc.opts); !slices.Equal(got, tc.want) {
			t.Errorf("defaultMethodForName(%q, %q) = %q; want %q", tc.name, tc.opts, got, tc.want)
		}
	}
}

func TestHeaderSupplied(t *testing.T) {
	for _, tt := range []struct {
		name   string
		option string
		value  string
		want   bool
	}{
		{"explicit value", "-H", "Accept: text/html", true},
		{"suppressed header", "-H", "Accept:", true},
		{"explicit empty value", "-H", "Accept;", true},
		{"semicolon with trailing space", "-H", "Accept; ", true},
		{"semicolon with trailing tab", "--header", "Accept;\t", true},
		{"case-insensitive empty value", "--header", "aCcEpT;", true},
		{"similarly named header", "-H", "Accept-Encoding;", false},
		{"bare name", "--header", "Accept", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := headerSupplied(args.Opts{tt.option, tt.value}, "Accept"); got != tt.want {
				t.Errorf("headerSupplied(%q, %q) = %t, want %t", tt.option, tt.value, got, tt.want)
			}
		})
	}
}

func TestWriteOutPreservesFormatting(t *testing.T) {
	if os.Getenv("CURLIE_TEST_WRITE_OUT") == "1" {
		os.Args = []string{
			"curlie",
			"--pretty",
			"-s",
			"-w", "size_request:  %{size_request}b\nsize_download: %{size_download}b\ntime_total:    %{time_total}s\n",
			os.Getenv("CURLIE_TEST_URL"),
		}
		main()
		return
	}

	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl not found in PATH")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	cmd := exec.Command(os.Args[0], "-test.run=^TestWriteOutPreservesFormatting$")
	cmd.Env = append(os.Environ(),
		"CURLIE_TEST_WRITE_OUT=1",
		"CURLIE_TEST_URL="+srv.URL,
		"NO_COLOR=1",
	)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("curlie failed: %v\nstdout: %s", err, out)
	}

	got := string(out)
	if !strings.HasPrefix(got, "{\n    \"ok\": true\n}\n") {
		t.Fatalf("expected pretty-printed JSON body, got %q", got)
	}
	for _, want := range []string{
		"size_request:  ",
		"size_download: 11b\n",
		"time_total:    ",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("expected output to contain %q, got %q", want, got)
		}
	}
	if !strings.HasSuffix(got, "s\n") {
		t.Errorf("expected trailing newline after write-out output, got %q", got)
	}
}
