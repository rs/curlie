package main

import (
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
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

func TestMultipartFormEndToEnd(t *testing.T) {
	if target := os.Getenv("CURLIE_TEST_MULTIPART_URL"); target != "" {
		secretPath := os.Getenv("CURLIE_TEST_MULTIPART_SECRET")
		uploadPath := os.Getenv("CURLIE_TEST_MULTIPART_UPLOAD")
		os.Args = []string{
			"curlie", "--form", "POST", target,
			"at_field=@" + secretPath,
			"lt_field=<" + secretPath,
			"upload@" + uploadPath + ";type=text/x-curlie-test",
		}
		main()
		return
	}

	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl not available")
	}

	tmpDir := t.TempDir()
	secretPath := filepath.Join(tmpDir, "secret.txt")
	const secretContent = "do-not-upload-this-secret"
	if err := os.WriteFile(secretPath, []byte(secretContent), 0o600); err != nil {
		t.Fatal(err)
	}

	uploadPath := filepath.Join(tmpDir, "upload.txt")
	const uploadContent = "expected upload content\n"
	const uploadType = "text/x-curlie-test"
	if err := os.WriteFile(uploadPath, []byte(uploadContent), 0o600); err != nil {
		t.Fatal(err)
	}

	type receivedPart struct {
		fileName    string
		contentType string
		body        string
	}
	var (
		mu      sync.Mutex
		parts   = map[string]receivedPart{}
		reqErr  error
		gotPost bool
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		gotPost = r.Method == http.MethodPost
		mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil {
			reqErr = err
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if mediaType != "multipart/form-data" {
			reqErr = errors.New("unexpected content type: " + mediaType)
			http.Error(w, reqErr.Error(), http.StatusBadRequest)
			return
		}
		mr := multipart.NewReader(r.Body, params["boundary"])
		for {
			p, err := mr.NextPart()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				reqErr = err
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			data, err := io.ReadAll(p)
			if err != nil {
				reqErr = err
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			parts[p.FormName()] = receivedPart{
				fileName:    p.FileName(),
				contentType: p.Header.Get("Content-Type"),
				body:        string(data),
			}
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	cmd := exec.Command(os.Args[0], "-test.run=^TestMultipartFormEndToEnd$")
	cmd.Env = append(os.Environ(),
		"CURLIE_TEST_MULTIPART_URL="+srv.URL,
		"CURLIE_TEST_MULTIPART_SECRET="+secretPath,
		"CURLIE_TEST_MULTIPART_UPLOAD="+uploadPath,
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("curlie exited with %v; output: %s", err, output)
	}

	mu.Lock()
	defer mu.Unlock()
	if reqErr != nil {
		t.Fatalf("server failed to parse multipart request: %v", reqErr)
	}
	if !gotPost {
		t.Fatalf("expected POST request")
	}
	if len(parts) != 3 {
		t.Fatalf("expected 3 multipart parts, got %d: %+v", len(parts), parts)
	}

	for _, tc := range []struct {
		name string
		want string
	}{
		{name: "at_field", want: "@" + secretPath},
		{name: "lt_field", want: "<" + secretPath},
	} {
		got, ok := parts[tc.name]
		if !ok {
			t.Fatalf("missing literal form field %q", tc.name)
		}
		if got.fileName != "" {
			t.Errorf("field %q unexpectedly uploaded filename %q", tc.name, got.fileName)
		}
		if got.body != tc.want {
			t.Errorf("field %q body = %q, want %q", tc.name, got.body, tc.want)
		}
	}

	gotUpload, ok := parts["upload"]
	if !ok {
		t.Fatalf("missing upload part")
	}
	if gotUpload.fileName != filepath.Base(uploadPath) {
		t.Errorf("upload filename = %q, want %q", gotUpload.fileName, filepath.Base(uploadPath))
	}
	if gotUpload.contentType != uploadType {
		t.Errorf("upload content type = %q, want %q", gotUpload.contentType, uploadType)
	}
	if gotUpload.body != uploadContent {
		t.Errorf("upload body = %q, want %q", gotUpload.body, uploadContent)
	}
}
