package main

import (
	"errors"
	"io"
	"maps"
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

func TestCurlFormRequest(t *testing.T) {
	if argv := os.Getenv("CURLIE_TEST_FORM_ARGS"); argv != "" {
		os.Args = append([]string{"curlie"}, strings.Split(argv, "\n")...)
		main()
		return
	}
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl not available")
	}

	upload := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(upload, []byte("file content"), 0o600); err != nil {
		t.Fatal(err)
	}

	requests := make(chan map[string]string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := map[string]string{"method": r.Method}
		defer func() { requests <- got }()
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		for name, values := range r.MultipartForm.Value {
			got[name] = strings.Join(values, ",")
		}
		for name, files := range r.MultipartForm.File {
			f, err := files[0].Open()
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			body, _ := io.ReadAll(f)
			f.Close()
			got[name] = files[0].Filename + ": " + string(body)
		}
	}))
	defer srv.Close()

	for _, argv := range [][]string{
		{"-F", "file=@" + upload, "--form", "path/name=hi", srv.URL},
		{srv.URL, "-F", "file=@" + upload, "--form", "path/name=hi"},
		{"-F", "file=@" + upload, "--form", "path/name=hi", "--", srv.URL},
		{"-F", "post", srv.URL, "file=@" + upload, "path/name=hi"},
	} {
		// A nil Stdin is the null device, not a terminal.
		cmd := exec.Command(os.Args[0], "-test.run=^TestCurlFormRequest$")
		cmd.Env = append(os.Environ(), "CURLIE_TEST_FORM_ARGS="+strings.Join(argv, "\n"))
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("curlie %q: %v; output: %s", argv, err, output)
		}
		got := <-requests
		want := map[string]string{"method": "POST", "file": "a.txt: file content", "path/name": "hi"}
		if !maps.Equal(got, want) {
			t.Errorf("curlie %q sent %q; want %q", argv, got, want)
		}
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
