package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/curlie/args"
	"github.com/rs/curlie/formatter"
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

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

var ansiCSIRegexp = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func requireCurl(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl not found in PATH")
	}
}

func TestRunHeadersAlwaysPrecedeJSONBody(t *testing.T) {
	requireCurl(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("X-Custom-Header", "test-value")
		_, _ = io.WriteString(w, `{"issuer":"https://example.com","authorization_endpoint":"https://example.com/oauth/authorize","scopes_supported":["read","write"],"resource_indicators_supported":true,"mcp_authorization_spec_version":"2025-06-18"}`)
	}))
	defer srv.Close()

	for i := 0; i < 20; i++ {
		var combined syncBuffer
		status := run(
			[]string{"curlie", srv.URL},
			strings.NewReader(""),
			&combined, &combined,
			true, true, true,
			formatter.DefaultColorScheme,
		)
		if status != 0 {
			t.Fatalf("iter %d: run status = %d, output:\n%s", i, status, combined.String())
		}

		raw := combined.String()
		stripped := ansiCSIRegexp.ReplaceAllString(raw, "")
		if strings.ContainsRune(stripped, '\x1b') {
			t.Fatalf("iter %d: split ANSI escape sequence in output:\n%q", i, raw)
		}

		hdrStatusIdx := strings.Index(stripped, "HTTP/1.1 200 OK")
		hdrCustomIdx := strings.Index(stripped, "X-Custom-Header: test-value")
		bodyStartIdx := strings.Index(stripped, "{\n")
		bodyEndIdx := strings.Index(stripped, `"mcp_authorization_spec_version"`)
		if hdrStatusIdx == -1 || hdrCustomIdx == -1 || bodyStartIdx == -1 || bodyEndIdx == -1 {
			t.Fatalf("iter %d: missing expected sections:\n%s", i, stripped)
		}
		if !(hdrStatusIdx < hdrCustomIdx && hdrCustomIdx < bodyStartIdx && bodyStartIdx < bodyEndIdx) {
			t.Fatalf("iter %d: headers did not precede body:\n%s", i, stripped)
		}
	}
}

func TestRunRedirectsHeadersBeforeBody(t *testing.T) {
	requireCurl(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/final", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Final-Header", "arrived")
		_, _ = io.WriteString(w, `{"redirected":true}`)
	}))
	defer srv.Close()

	var combined syncBuffer
	status := run(
		[]string{"curlie", "-L", srv.URL + "/redirect"},
		strings.NewReader(""),
		&combined, &combined,
		true, true, true,
		formatter.DefaultColorScheme,
	)
	if status != 0 {
		t.Fatalf("status = %d, output:\n%s", status, combined.String())
	}

	stripped := ansiCSIRegexp.ReplaceAllString(combined.String(), "")
	idx302 := strings.Index(stripped, "HTTP/1.1 302 Found")
	idx200 := strings.Index(stripped, "HTTP/1.1 200 OK")
	idxFinalHdr := strings.Index(stripped, "X-Final-Header: arrived")
	idxBody := strings.Index(stripped, `"redirected"`)
	if idx302 == -1 || idx200 == -1 || idxFinalHdr == -1 || idxBody == -1 {
		t.Fatalf("missing expected output sections:\n%s", stripped)
	}
	if !(idx302 < idx200 && idx200 < idxFinalHdr && idxFinalHdr < idxBody) {
		t.Fatalf("redirect headers and final headers must both precede body:\n%s", stripped)
	}
}

func TestRun100ContinueHeadersBeforeBody(t *testing.T) {
	requireCurl(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()

		buf := make([]byte, 4096)
		_, _ = conn.Read(buf)
		_, _ = io.WriteString(conn, "HTTP/1.1 100 Continue\r\n\r\n")
		_, _ = conn.Read(buf)
		_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 11\r\n\r\n{\"ok\":true}")
	}()

	var combined syncBuffer
	status := run(
		[]string{"curlie", "-H", "Expect: 100-continue", "-d", `{"a":1}`, "http://" + ln.Addr().String() + "/"},
		strings.NewReader(""),
		&combined, &combined,
		true, true, true,
		formatter.DefaultColorScheme,
	)
	<-done
	if status != 0 {
		t.Fatalf("status = %d, output:\n%s", status, combined.String())
	}

	stripped := ansiCSIRegexp.ReplaceAllString(combined.String(), "")
	idx100 := strings.Index(stripped, "HTTP/1.1 100 Continue")
	idx200 := strings.Index(stripped, "HTTP/1.1 200 OK")
	idxBody := strings.Index(stripped, `"ok"`)
	if idx100 == -1 || idx200 == -1 || idxBody == -1 {
		t.Fatalf("missing expected sections:\n%s", stripped)
	}
	if !(idx100 < idx200 && idx200 < idxBody) {
		t.Fatalf("100 Continue and 200 OK headers must precede body:\n%s", stripped)
	}
}

func TestRunEmptyBody(t *testing.T) {
	requireCurl(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	var stdout, stderr syncBuffer
	status := run(
		[]string{"curlie", srv.URL},
		strings.NewReader(""),
		&stdout, &stderr,
		true, true, true,
		formatter.ColorScheme{},
	)
	if status != 0 {
		t.Fatalf("status = %d, stderr:\n%s", status, stderr.String())
	}
	if !strings.Contains(stderr.String(), "HTTP/1.1 204 No Content") {
		t.Fatalf("expected 204 header on stderr, got %q", stderr.String())
	}
	if stdout.String() != "" {
		t.Fatalf("expected empty stdout for 204, got %q", stdout.String())
	}
}

func TestRunLargeStreamingBody(t *testing.T) {
	requireCurl(t)
	payload := strings.Repeat("a", 1500*1024)
	body := fmt.Sprintf(`{"data":%q}`, payload)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}))
	defer srv.Close()

	var combined syncBuffer
	status := run(
		[]string{"curlie", srv.URL},
		strings.NewReader(""),
		&combined, &combined,
		true, false, true, // raw stdout, terminal stderr
		formatter.ColorScheme{},
	)
	if status != 0 {
		t.Fatalf("status = %d, output len=%d", status, len(combined.String()))
	}

	got := combined.String()
	hdrIdx := strings.Index(got, "HTTP/1.1 200 OK")
	bodyIdx := strings.Index(got, body)
	if hdrIdx == -1 || bodyIdx == -1 {
		t.Fatalf("missing headers or full body (len=%d)", len(got))
	}
	if hdrIdx >= bodyIdx {
		t.Fatalf("headers (%d) must precede body (%d)", hdrIdx, bodyIdx)
	}
}

func assertStreamsBeforeCompletion(t *testing.T, buildArgv func(url string) []string, firstChunk, firstMarker string, stdoutIsTerm, stderrIsTerm bool, scheme formatter.ColorScheme) (string, string) {
	t.Helper()
	firstEventReceived := make(chan struct{})
	var releaseOnce sync.Once
	releaseServer := func() {
		releaseOnce.Do(func() {
			close(firstEventReceived)
		})
	}
	defer releaseServer()

	const secondChunk = "data: event-1\n\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		_, _ = io.WriteString(w, firstChunk)
		if flusher != nil {
			flusher.Flush()
		}
		select {
		case <-firstEventReceived:
		case <-r.Context().Done():
			return
		case <-time.After(5 * time.Second):
			return
		}
		_, _ = io.WriteString(w, secondChunk)
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer srv.Close()

	pr, pw := io.Pipe()
	defer pr.Close()
	var stderr syncBuffer
	done := make(chan int, 1)
	go func() {
		done <- run(
			buildArgv(srv.URL),
			strings.NewReader(""),
			pw, &stderr,
			true, stdoutIsTerm, stderrIsTerm,
			scheme,
		)
		_ = pw.Close()
	}()

	type readChunk struct {
		data string
		err  error
	}
	chunks := make(chan readChunk, 16)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := pr.Read(buf)
			if n > 0 {
				chunks <- readChunk{data: string(buf[:n])}
			}
			if err != nil {
				chunks <- readChunk{err: err}
				return
			}
		}
	}()

	var out strings.Builder
	signaled := false
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()

readLoop:
	for {
		select {
		case ch := <-chunks:
			if ch.data != "" {
				out.WriteString(ch.data)
				if !signaled && strings.Contains(out.String(), firstMarker) {
					signaled = true
					releaseServer()
				}
			}
			if ch.err == io.EOF {
				break readLoop
			}
			if ch.err != nil {
				t.Fatal(ch.err)
			}
		case <-deadline.C:
			t.Fatalf("timed out waiting for streamed response (signaled=%t, outLen=%d, stderr=%q)", signaled, out.Len(), stderr.String())
		}
	}

	if !signaled {
		t.Fatalf("first body chunk never arrived before server closed; outLen=%d, stderr=%q", out.Len(), stderr.String())
	}

	var status int
	select {
	case status = <-done:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for run() to return")
	}
	if status != 0 {
		t.Fatalf("status = %d, stderr:\n%s", status, stderr.String())
	}
	if !strings.Contains(out.String(), secondChunk) {
		t.Fatalf("missing second chunk %q in stdout (len=%d)", secondChunk, out.Len())
	}
	return out.String(), stderr.String()
}

func TestRunNoBufferStreaming(t *testing.T) {
	requireCurl(t)
	_, stderrOut := assertStreamsBeforeCompletion(
		t,
		func(url string) []string { return []string{"curlie", "-N", url} },
		"data: event-0\n\n",
		"data: event-0",
		true, true,
		formatter.DefaultColorScheme,
	)
	strippedErr := ansiCSIRegexp.ReplaceAllString(stderrOut, "")
	if !strings.Contains(strippedErr, "HTTP/1.1 200 OK") {
		t.Fatalf("expected headers on stderr, got %q", strippedErr)
	}
}

func TestRunStreamingNegatedVerbose(t *testing.T) {
	requireCurl(t)
	// Exceed curl's stdio pipe buffer (while staying well under OutputSync's 1 MiB cap)
	// so curl flushes the first chunk without -N while keeping the connection open.
	firstChunk := "data: event-0 " + strings.Repeat("a", 16*1024) + "\n\n"
	_, stderrOut := assertStreamsBeforeCompletion(
		t,
		func(url string) []string { return []string{"curlie", "-v", "--no-verbose", url} },
		firstChunk,
		"data: event-0 ",
		false, false,
		formatter.ColorScheme{},
	)
	if stderrOut != "" {
		t.Fatalf("expected empty stderr with -v --no-verbose, got %q", stderrOut)
	}
}

func TestRunStreamingCurlConfigNoVerbose(t *testing.T) {
	requireCurl(t)
	t.Run("with_config_no_buffer", func(t *testing.T) {
		cfgPath := filepath.Join(t.TempDir(), "curl.cfg")
		if err := os.WriteFile(cfgPath, []byte("no-verbose\nno-buffer\n"), 0600); err != nil {
			t.Fatal(err)
		}
		_, stderrOut := assertStreamsBeforeCompletion(
			t,
			func(url string) []string { return []string{"curlie", "-v", "-K", cfgPath, url} },
			"data: event-0\n\n",
			"data: event-0",
			false, false,
			formatter.ColorScheme{},
		)
		if stderrOut != "" {
			t.Fatalf("expected empty stderr with -K no-verbose config, got %q", stderrOut)
		}
	})

	t.Run("without_no_buffer", func(t *testing.T) {
		cfgPath := filepath.Join(t.TempDir(), "curl.cfg")
		if err := os.WriteFile(cfgPath, []byte("no-verbose\n"), 0600); err != nil {
			t.Fatal(err)
		}
		firstChunk := "data: event-0 " + strings.Repeat("c", 16*1024) + "\n\n"
		_, stderrOut := assertStreamsBeforeCompletion(
			t,
			func(url string) []string { return []string{"curlie", "-v", "-K", cfgPath, url} },
			firstChunk,
			"data: event-0 ",
			false, false,
			formatter.ColorScheme{},
		)
		if stderrOut != "" {
			t.Fatalf("expected empty stderr with -K no-verbose config, got %q", stderrOut)
		}
	})
}

func TestRunStreamingVerboseHeadersStillStream(t *testing.T) {
	requireCurl(t)
	firstChunk := "data: event-0 " + strings.Repeat("b", 16*1024) + "\n\n"
	_, stderrOut := assertStreamsBeforeCompletion(
		t,
		func(url string) []string { return []string{"curlie", "-v", url} },
		firstChunk,
		"data: event-0 ",
		false, false,
		formatter.ColorScheme{},
	)
	if !strings.Contains(stderrOut, "HTTP/1.1 200 OK") {
		t.Fatalf("expected verbose headers on stderr, got %q", stderrOut)
	}
}

func TestRunSilentMode(t *testing.T) {
	requireCurl(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"quiet":true}`)
	}))
	defer srv.Close()

	var stdout, stderr syncBuffer
	status := run(
		[]string{"curlie", "-s", srv.URL},
		strings.NewReader(""),
		&stdout, &stderr,
		true, true, true,
		formatter.ColorScheme{},
	)
	if status != 0 {
		t.Fatalf("status = %d, stderr:\n%s", status, stderr.String())
	}
	if stderr.String() != "" {
		t.Fatalf("expected empty stderr in silent mode, got %q", stderr.String())
	}
	if !strings.Contains(stdout.String(), `"quiet": true`) {
		t.Fatalf("expected formatted JSON on stdout, got %q", stdout.String())
	}
}

func TestRunCurlErrorWithoutHeaders(t *testing.T) {
	requireCurl(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedAddr := ln.Addr().String()
	_ = ln.Close()

	var stdout, stderr syncBuffer
	status := run(
		[]string{"curlie", "http://" + closedAddr + "/"},
		strings.NewReader(""),
		&stdout, &stderr,
		true, true, true,
		formatter.ColorScheme{},
	)
	if status == 0 {
		t.Fatalf("expected non-zero exit status on connection refused")
	}
	if !strings.Contains(stderr.String(), "curl:") {
		t.Fatalf("expected curl error diagnostic on stderr, got %q", stderr.String())
	}
	if stdout.String() != "" {
		t.Fatalf("expected empty stdout on connection refused, got %q", stdout.String())
	}
}

// TestRunNextMultiTransferOrdering verifies the best-effort ordering contract
// for multi-transfer (--next) invocations sharing a destination: each
// transfer's headers precede its own body when stderr's rollover marker is
// read before that transfer's body, and overall header/body order across
// transfers is preserved. Because curl writes stdout and stderr to separate OS
// pipes with no cross-pipe barrier between transfers, trailing stdout bytes
// from transfer 1 can be buffered until transfer 2's headers finish if stderr
// drains faster than stdout.
func TestRunNextMultiTransferOrdering(t *testing.T) {
	requireCurl(t)
	// Keep payloads above curl's stdio pipe buffer while well below OutputSync's 1 MiB cap.
	pad := strings.Repeat("x", 16*1024)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/one":
			w.Header().Set("X-Transfer", "one")
			fmt.Fprintf(w, `{"transfer":"first","pad":%q}`, pad)
		case "/two":
			w.Header().Set("X-Transfer", "two")
			fmt.Fprintf(w, `{"transfer":"second","pad":%q}`, pad)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	for i := 0; i < 20; i++ {
		var combined syncBuffer
		status := run(
			[]string{"curlie", "-v", "--url", srv.URL + "/one", "--next", "--url", srv.URL + "/two"},
			strings.NewReader(""),
			&combined, &combined,
			true, true, true,
			formatter.DefaultColorScheme,
		)
		if status != 0 {
			t.Fatalf("iter %d: status = %d, output len=%d", i, status, len(combined.String()))
		}

		raw := combined.String()
		stripped := ansiCSIRegexp.ReplaceAllString(raw, "")
		if strings.ContainsRune(stripped, '\x1b') {
			t.Fatalf("iter %d: split ANSI escape sequence in output", i)
		}

		idxH1 := strings.Index(stripped, "X-Transfer: one")
		idxB1 := strings.Index(stripped, `"first"`)
		idxH2 := strings.Index(stripped, "X-Transfer: two")
		idxB2 := strings.Index(stripped, `"second"`)
		if idxH1 == -1 || idxB1 == -1 || idxH2 == -1 || idxB2 == -1 {
			t.Fatalf("iter %d: missing expected sections (H1=%d B1=%d H2=%d B2=%d)", i, idxH1, idxB1, idxH2, idxB2)
		}
		if !(idxH1 < idxB1 && idxH2 < idxB2 && idxH1 < idxH2 && idxB1 < idxB2) {
			t.Fatalf("iter %d: multi-transfer ordering violated (H1=%d B1=%d H2=%d B2=%d)",
				i, idxH1, idxB1, idxH2, idxB2)
		}
	}
}

type blockedTestWriter struct {
	startedOnce sync.Once
	started     chan struct{}
	unblock     <-chan struct{}
	buf         syncBuffer
}

func (w *blockedTestWriter) Write(p []byte) (int, error) {
	w.startedOnce.Do(func() {
		close(w.started)
	})
	<-w.unblock
	return w.buf.Write(p)
}

type notifySyncBuffer struct {
	syncBuffer
	wrote chan struct{}
}

func (b *notifySyncBuffer) Write(p []byte) (int, error) {
	n, err := b.syncBuffer.Write(p)
	if n > 0 {
		select {
		case b.wrote <- struct{}{}:
		default:
		}
	}
	return n, err
}

func TestRunRedirectedStreamsIndependentWithBlockedWriter(t *testing.T) {
	requireCurl(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Independent", "yes")
		_, _ = io.WriteString(w, `{"independent":true}`+"\n")
	}))
	defer srv.Close()

	t.Run("blocked_stdout_does_not_block_stderr", func(t *testing.T) {
		unblockOut := make(chan struct{})
		blockedOut := &blockedTestWriter{
			started: make(chan struct{}),
			unblock: unblockOut,
		}
		errFlow := &notifySyncBuffer{wrote: make(chan struct{}, 16)}

		done := make(chan int, 1)
		go func() {
			done <- run(
				[]string{"curlie", "-v", srv.URL},
				strings.NewReader(""),
				blockedOut, errFlow,
				true, false, false,
				formatter.ColorScheme{},
			)
		}()

		select {
		case <-blockedOut.started:
		case <-time.After(3 * time.Second):
			close(unblockOut)
			t.Fatal("timed out waiting for stdout writer to block")
		}

		deadline := time.NewTimer(3 * time.Second)
		defer deadline.Stop()
		for !strings.Contains(errFlow.String(), "X-Independent: yes") {
			select {
			case <-errFlow.wrote:
			case <-deadline.C:
				close(unblockOut)
				t.Fatalf("stderr did not deliver headers while stdout was blocked; got %q", errFlow.String())
			}
		}

		close(unblockOut)
		select {
		case status := <-done:
			if status != 0 {
				t.Fatalf("status = %d, stderr:\n%s", status, errFlow.String())
			}
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for run() to exit after unblocking stdout")
		}
		if !strings.Contains(blockedOut.buf.String(), `"independent":true`) {
			t.Fatalf("expected stdout body after unblock, got %q", blockedOut.buf.String())
		}
	})

	t.Run("blocked_stderr_does_not_block_stdout", func(t *testing.T) {
		unblockErr := make(chan struct{})
		blockedErr := &blockedTestWriter{
			started: make(chan struct{}),
			unblock: unblockErr,
		}
		outFlow := &notifySyncBuffer{wrote: make(chan struct{}, 16)}

		done := make(chan int, 1)
		go func() {
			done <- run(
				[]string{"curlie", "-v", srv.URL},
				strings.NewReader(""),
				outFlow, blockedErr,
				true, false, false,
				formatter.ColorScheme{},
			)
		}()

		select {
		case <-blockedErr.started:
		case <-time.After(3 * time.Second):
			close(unblockErr)
			t.Fatal("timed out waiting for stderr writer to block")
		}

		deadline := time.NewTimer(3 * time.Second)
		defer deadline.Stop()
		for !strings.Contains(outFlow.String(), `"independent":true`) {
			select {
			case <-outFlow.wrote:
			case <-deadline.C:
				close(unblockErr)
				t.Fatalf("stdout did not deliver body while stderr was blocked; got %q", outFlow.String())
			}
		}

		close(unblockErr)
		select {
		case status := <-done:
			if status != 0 {
				t.Fatalf("status = %d, stderr:\n%s", status, blockedErr.buf.String())
			}
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for run() to exit after unblocking stderr")
		}
		if !strings.Contains(blockedErr.buf.String(), "X-Independent: yes") {
			t.Fatalf("expected stderr headers after unblock, got %q", blockedErr.buf.String())
		}
	})
}

func TestRunSharedRedirectedStreamsStillStream(t *testing.T) {
	requireCurl(t)

	for _, tc := range []struct {
		name      string
		buildArgv func(t *testing.T, url string) []string
		chunkPad  int
	}{
		{
			name: "negated_verbose",
			buildArgv: func(_ *testing.T, url string) []string {
				return []string{"curlie", "-v", "--no-verbose", url}
			},
			chunkPad: 16 * 1024,
		},
		{
			name: "curl_config_no_verbose",
			buildArgv: func(t *testing.T, url string) []string {
				cfgPath := filepath.Join(t.TempDir(), "curl.cfg")
				if err := os.WriteFile(cfgPath, []byte("no-verbose\n"), 0600); err != nil {
					t.Fatal(err)
				}
				return []string{"curlie", "-v", "-K", cfgPath, url}
			},
			chunkPad: 16 * 1024,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			firstChunk := "data: event-0 " + strings.Repeat("s", tc.chunkPad) + "\n\n"
			const secondChunk = "data: event-1\n\n"

			firstReceived := make(chan struct{})
			var releaseOnce sync.Once
			releaseServer := func() {
				releaseOnce.Do(func() {
					close(firstReceived)
				})
			}
			defer releaseServer()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				flusher, _ := w.(http.Flusher)
				_, _ = io.WriteString(w, firstChunk)
				if flusher != nil {
					flusher.Flush()
				}
				select {
				case <-firstReceived:
				case <-r.Context().Done():
					return
				case <-time.After(5 * time.Second):
					return
				}
				_, _ = io.WriteString(w, secondChunk)
				if flusher != nil {
					flusher.Flush()
				}
			}))
			defer srv.Close()

			pr, pw := io.Pipe()
			defer pr.Close()

			done := make(chan int, 1)
			argv := tc.buildArgv(t, srv.URL)
			go func() {
				done <- run(
					argv,
					strings.NewReader(""),
					pw, pw,
					true, false, false,
					formatter.ColorScheme{},
				)
				_ = pw.Close()
			}()

			type readChunk struct {
				data string
				err  error
			}
			chunks := make(chan readChunk, 16)
			go func() {
				buf := make([]byte, 4096)
				for {
					n, err := pr.Read(buf)
					if n > 0 {
						chunks <- readChunk{data: string(buf[:n])}
					}
					if err != nil {
						chunks <- readChunk{err: err}
						return
					}
				}
			}()

			var out strings.Builder
			signaled := false
			deadline := time.NewTimer(3 * time.Second)
			defer deadline.Stop()

		readLoop:
			for {
				select {
				case ch := <-chunks:
					if ch.data != "" {
						out.WriteString(ch.data)
						if !signaled && strings.Contains(out.String(), "data: event-0 ") {
							signaled = true
							releaseServer()
						}
					}
					if ch.err == io.EOF {
						break readLoop
					}
					if ch.err != nil {
						t.Fatal(ch.err)
					}
				case <-deadline.C:
					t.Fatalf("timed out waiting for shared-stream response (signaled=%t, outLen=%d)", signaled, out.Len())
				}
			}

			if !signaled {
				t.Fatalf("first chunk never arrived before server closed")
			}
			select {
			case status := <-done:
				if status != 0 {
					t.Fatalf("status = %d", status)
				}
			case <-time.After(3 * time.Second):
				t.Fatalf("timed out waiting for run() to return")
			}
			if !strings.Contains(out.String(), secondChunk) {
				t.Fatalf("missing second chunk in output")
			}
		})
	}
}

func readHTTPRequest(conn net.Conn) error {
	var req bytes.Buffer
	buf := make([]byte, 4096)
	for !bytes.Contains(req.Bytes(), []byte("\r\n\r\n")) {
		n, err := conn.Read(buf)
		if n > 0 {
			req.Write(buf[:n])
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func TestRunParallelTransfersDoNotBlockBodyOnSlowHeaders(t *testing.T) {
	requireCurl(t)

	for _, tc := range []struct {
		name string
		flag string
	}{
		{name: "short_Z", flag: "-Z"},
		{name: "long_parallel", flag: "--parallel"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lnA, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer lnA.Close()

			lnB, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer lnB.Close()

			bodyB := "B_START:" + strings.Repeat("b", 32*1024-len("B_START:")-len(":B_END")) + ":B_END"

			bHeadersVisible := make(chan struct{})
			aHeadersVisible := make(chan struct{})
			releaseA := make(chan struct{})

			var bHeadersOnce, aHeadersOnce, releaseOnce sync.Once
			signalBHeaders := func() { bHeadersOnce.Do(func() { close(bHeadersVisible) }) }
			signalAHeaders := func() { aHeadersOnce.Do(func() { close(aHeadersVisible) }) }
			closeReleaseA := func() { releaseOnce.Do(func() { close(releaseA) }) }
			defer func() {
				signalBHeaders()
				signalAHeaders()
				closeReleaseA()
			}()

			errCh := make(chan error, 2)
			var wg sync.WaitGroup
			wg.Add(2)

			go func() {
				defer wg.Done()
				conn, err := lnA.Accept()
				if err != nil {
					errCh <- fmt.Errorf("accept A: %w", err)
					return
				}
				defer conn.Close()

				if err := readHTTPRequest(conn); err != nil {
					errCh <- fmt.Errorf("read A: %w", err)
					return
				}

				select {
				case <-bHeadersVisible:
				case <-time.After(3 * time.Second):
					errCh <- fmt.Errorf("timed out waiting for B headers before A started")
					return
				}

				// Start A's header block and delay completion while B streams its body.
				if _, err := io.WriteString(conn, "HTTP/1.1 200 OK\r\nX-Transfer: A\r\n"); err != nil {
					errCh <- fmt.Errorf("write partial header A: %w", err)
					return
				}

				select {
				case <-releaseA:
				case <-time.After(2 * time.Second):
				}

				_, _ = io.WriteString(conn, "Content-Type: text/plain\r\nContent-Length: 4\r\n\r\ndone")
			}()

			go func() {
				defer wg.Done()
				conn, err := lnB.Accept()
				if err != nil {
					errCh <- fmt.Errorf("accept B: %w", err)
					return
				}
				defer conn.Close()

				if err := readHTTPRequest(conn); err != nil {
					errCh <- fmt.Errorf("read B: %w", err)
					return
				}

				if _, err := fmt.Fprintf(conn, "HTTP/1.1 200 OK\r\nContent-Type: text/plain\r\nX-Transfer: B\r\nContent-Length: %d\r\n\r\n", len(bodyB)); err != nil {
					errCh <- fmt.Errorf("write headers B: %w", err)
					return
				}

				select {
				case <-aHeadersVisible:
				case <-time.After(3 * time.Second):
					errCh <- fmt.Errorf("timed out waiting for A partial headers before B body")
					return
				}

				if _, err := io.WriteString(conn, bodyB); err != nil {
					errCh <- fmt.Errorf("write body B: %w", err)
					return
				}
			}()

			pr, pw := io.Pipe()
			defer pr.Close()

			done := make(chan int, 1)
			argv := []string{
				"curlie", "-v", tc.flag,
				"--url", "http://" + lnA.Addr().String() + "/a",
				"--url", "http://" + lnB.Addr().String() + "/b",
			}
			go func() {
				done <- run(
					argv,
					strings.NewReader(""),
					pw, pw,
					true, false, false,
					formatter.ColorScheme{},
				)
				_ = pw.Close()
			}()

			type readChunk struct {
				data string
				err  error
			}
			chunks := make(chan readChunk, 32)
			go func() {
				buf := make([]byte, 4096)
				for {
					n, err := pr.Read(buf)
					if n > 0 {
						chunks <- readChunk{data: string(buf[:n])}
					}
					if err != nil {
						chunks <- readChunk{err: err}
						return
					}
				}
			}()

			var out strings.Builder
			bBodyArrived := false
			deadline := time.NewTimer(1 * time.Second)
			defer deadline.Stop()

		readLoop:
			for {
				select {
				case ch := <-chunks:
					if ch.data != "" {
						out.WriteString(ch.data)
						s := out.String()
						if strings.Contains(s, "X-Transfer: B") {
							signalBHeaders()
						}
						if strings.Contains(s, "X-Transfer: A") {
							signalAHeaders()
						}
						if !bBodyArrived && strings.Contains(s, "B_START:") && strings.Contains(s, ":B_END") {
							bBodyArrived = true
							if !deadline.Stop() {
								select {
								case <-deadline.C:
								default:
								}
							}
							deadline.Reset(3 * time.Second)
							closeReleaseA()
						}
					}
					if ch.err == io.EOF {
						break readLoop
					}
					if ch.err != nil {
						t.Fatal(ch.err)
					}
				case <-deadline.C:
					closeReleaseA()
					if !bBodyArrived {
						t.Fatalf("timed out waiting for B's 32 KiB body before A completed its headers; outLen=%d", out.Len())
					}
					t.Fatalf("timed out waiting for output EOF after B body arrived; outLen=%d", out.Len())
				}
			}

			if !bBodyArrived {
				t.Fatalf("B's 32 KiB body did not arrive before EOF; outLen=%d", out.Len())
			}

			select {
			case status := <-done:
				if status != 0 {
					t.Fatalf("status = %d, output:\n%s", status, out.String())
				}
			case <-time.After(3 * time.Second):
				t.Fatal("timed out waiting for run() to return")
			}

			wg.Wait()
			close(errCh)
			for err := range errCh {
				t.Fatal(err)
			}

			got := out.String()
			if !strings.Contains(got, bodyB) {
				t.Fatalf("missing complete 32 KiB body B in output (len=%d)", len(got))
			}
			if !strings.Contains(got, "done") {
				t.Fatalf("missing transfer A body in output (len=%d)", len(got))
			}
		})
	}
}

func TestRunNegatedParallelKeepsHeadersBeforeBody(t *testing.T) {
	requireCurl(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Negated-Parallel", "buffered")
		_, _ = io.WriteString(w, `{"parallel":false}`)
	}))
	defer srv.Close()

	for i := 0; i < 20; i++ {
		var combined syncBuffer
		status := run(
			[]string{"curlie", "-v", "--parallel", "--no-parallel", srv.URL},
			strings.NewReader(""),
			&combined, &combined,
			true, true, true,
			formatter.DefaultColorScheme,
		)
		if status != 0 {
			t.Fatalf("iter %d: status = %d, output:\n%s", i, status, combined.String())
		}

		stripped := ansiCSIRegexp.ReplaceAllString(combined.String(), "")
		idxStatus := strings.Index(stripped, "HTTP/1.1 200 OK")
		idxHdr := strings.Index(stripped, "X-Negated-Parallel: buffered")
		idxBody := strings.Index(stripped, `"parallel": false`)
		if idxStatus == -1 || idxHdr == -1 || idxBody == -1 {
			t.Fatalf("iter %d: missing expected sections:\n%s", i, stripped)
		}
		if !(idxStatus < idxHdr && idxHdr < idxBody) {
			t.Fatalf("iter %d: headers did not precede body with --parallel --no-parallel:\n%s", i, stripped)
		}
	}
}
