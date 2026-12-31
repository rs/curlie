package formatter

import (
	"bytes"
	"errors"
	"io"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestOutputSyncBuffersUntilRelease(t *testing.T) {
	var out, errBuf bytes.Buffer
	osync := NewOutputSync(&out, &errBuf, true)

	if _, err := osync.Stdout().Write([]byte(`{"early":true}`)); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 {
		t.Fatalf("expected stdout to be buffered before Release, got %q", out.String())
	}

	if _, err := osync.Stderr().Write([]byte("HTTP/1.1 200 OK\r\n\r\n")); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 {
		t.Fatalf("expected stdout to remain buffered while stderr writes, got %q", out.String())
	}

	osync.Release()
	if got := out.String(); got != `{"early":true}` {
		t.Fatalf("after Release, out = %q, want %q", got, `{"early":true}`)
	}

	// Subsequent writes go directly through without buffering.
	if _, err := osync.Stdout().Write([]byte("\n")); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "{\"early\":true}\n" {
		t.Fatalf("after pass-through write, out = %q", got)
	}
}

func TestOutputSyncConcurrentHeadersAndJSONNoInterleaving(t *testing.T) {
	ansiCSI := regexp.MustCompile(`\x1b\[[0-9;]*m`)

	for iter := 0; iter < 50; iter++ {
		var combined lockedBuffer
		osync := NewOutputSync(&combined, &combined, true)

		hc := &HeaderCleaner{
			Out: &HeaderColorizer{
				Out:    osync.Stderr(),
				Scheme: DefaultColorScheme,
			},
			Verbose:       true,
			OnHeadersDone: osync.Release,
		}
		jsonOut := &JSON{
			Out:    osync.Stdout(),
			Scheme: DefaultColorScheme,
		}

		headerChunks := [][]byte{
			[]byte("* Trying 127.0.0.1...\n> GET /oauth HTTP/2\r\n> \r\n"),
			[]byte("< HTTP/2 200 \r\n< content-type: application/json\r\n"),
			[]byte("< x-request-id: 12345\r\n< \r\n"),
			[]byte("{ [500 bytes data]\n* Connection #0 left intact\n"),
		}
		bodyChunks := [][]byte{
			[]byte(`{"issuer":"https://mcp.clickup.com",`),
			[]byte(`"authorization_endpoint":"https://mcp.clickup.com/oauth/authorize",`),
			[]byte(`"resource_indicators_supported":true,`),
			[]byte(`"mcp_authorization_spec_version":"2025-06-18"}`),
		}

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			for _, c := range bodyChunks {
				if _, err := jsonOut.Write(c); err != nil {
					t.Errorf("json write failed: %v", err)
				}
			}
		}()
		go func() {
			defer wg.Done()
			for _, c := range headerChunks {
				if _, err := hc.Write(c); err != nil {
					t.Errorf("header write failed: %v", err)
				}
			}
		}()
		wg.Wait()
		if err := osync.Flush(); err != nil {
			t.Fatal(err)
		}

		got := combined.String()
		stripped := ansiCSI.ReplaceAllString(got, "")

		// Verify no leftover fragments of broken ANSI codes (e.g. "4m" or bare ESC).
		if strings.ContainsRune(stripped, '\x1b') {
			t.Fatalf("iter %d: incomplete ANSI escape left in output:\n%q", iter, got)
		}

		hdrIdx := strings.Index(stripped, "HTTP/2 200")
		endHdrIdx := strings.Index(stripped, "x-request-id: 12345")
		bodyIdx := strings.Index(stripped, `"issuer"`)
		if hdrIdx == -1 || endHdrIdx == -1 || bodyIdx == -1 {
			t.Fatalf("iter %d: missing expected sections in output:\n%s", iter, stripped)
		}
		if !(hdrIdx < endHdrIdx && endHdrIdx < bodyIdx) {
			t.Fatalf("iter %d: headers and body interleaved! hdrIdx=%d endHdrIdx=%d bodyIdx=%d\n%s",
				iter, hdrIdx, endHdrIdx, bodyIdx, stripped)
		}
	}
}

func TestOutputSyncFlushWithoutRelease(t *testing.T) {
	var out, errBuf bytes.Buffer
	osync := NewOutputSync(&out, &errBuf, true)

	if _, err := osync.Stdout().Write([]byte("curl 8.5.0\n")); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 {
		t.Fatalf("expected buffered output before Flush")
	}
	if err := osync.Flush(); err != nil {
		t.Fatal(err)
	}
	if out.String() != "curl 8.5.0\n" {
		t.Fatalf("got %q, want %q", out.String(), "curl 8.5.0\n")
	}
}

func TestOutputSyncBufferCapSpillover(t *testing.T) {
	var out, errBuf bytes.Buffer
	osync := NewOutputSync(&out, &errBuf, true)
	osync.maxBuf = 16

	if _, err := osync.Stdout().Write([]byte("0123456789")); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 {
		t.Fatalf("expected output under cap to remain buffered, got %q", out.String())
	}

	// Exceeding maxBuf flushes pending and writes new data directly.
	if _, err := osync.Stdout().Write([]byte("abcdefghij")); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "0123456789abcdefghij" {
		t.Fatalf("after cap spillover, out = %q, want %q", got, "0123456789abcdefghij")
	}
	if err := osync.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "0123456789abcdefghij" {
		t.Fatalf("after Flush, out = %q, want %q", got, "0123456789abcdefghij")
	}
}

func TestOutputSyncUnbufferedModeSerializesWrites(t *testing.T) {
	var combined lockedBuffer
	osync := NewOutputSync(&combined, &combined, false)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			if _, err := osync.Stdout().Write([]byte("OUT_LINE\n")); err != nil {
				t.Errorf("stdout write error: %v", err)
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			if _, err := osync.Stderr().Write([]byte("ERR_LINE\n")); err != nil {
				t.Errorf("stderr write error: %v", err)
			}
		}
	}()
	wg.Wait()

	for _, line := range strings.Split(strings.TrimSpace(combined.String()), "\n") {
		if line != "OUT_LINE" && line != "ERR_LINE" {
			t.Fatalf("interleaved line detected: %q", line)
		}
	}
}

type failingWriter struct {
	err error
}

func (f failingWriter) Write([]byte) (int, error) {
	return 0, f.err
}

func TestOutputSyncPropagatesFlushError(t *testing.T) {
	wantErr := errors.New("broken pipe")
	var errBuf bytes.Buffer
	osync := NewOutputSync(failingWriter{err: wantErr}, &errBuf, true)

	if _, err := osync.Stdout().Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	osync.Release()

	if err := osync.Flush(); !errors.Is(err, wantErr) {
		t.Fatalf("Flush() error = %v, want %v", err, wantErr)
	}
	if _, err := osync.Stdout().Write([]byte("more")); !errors.Is(err, wantErr) {
		t.Fatalf("subsequent Write() error = %v, want %v", err, wantErr)
	}
}

type zeroWriter struct{}

func (zeroWriter) Write([]byte) (int, error) {
	return 0, nil
}

func TestOutputSyncHandlesZeroLengthShortWrite(t *testing.T) {
	var errBuf bytes.Buffer
	osync := NewOutputSync(zeroWriter{}, &errBuf, true)
	if _, err := osync.Stdout().Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	if err := osync.Flush(); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("Flush() error = %v, want io.ErrShortWrite", err)
	}
}

type signalWriter struct {
	lockedBuffer
	wrote chan struct{}
}

func (w *signalWriter) Write(p []byte) (int, error) {
	n, err := w.lockedBuffer.Write(p)
	if n > 0 {
		select {
		case w.wrote <- struct{}{}:
		default:
		}
	}
	return n, err
}

func TestOutputSyncGraceTimerReleasesWhenNoHeadersArrive(t *testing.T) {
	out := &signalWriter{wrote: make(chan struct{}, 4)}
	var errBuf lockedBuffer
	osync := NewOutputSync(out, &errBuf, true)
	osync.grace = 15 * time.Millisecond

	if _, err := osync.Stdout().Write([]byte("chunk-0\n")); err != nil {
		t.Fatal(err)
	}

	select {
	case <-out.wrote:
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for grace timer to release buffered stdout")
	}
	if got := out.String(); got != "chunk-0\n" {
		t.Fatalf("got %q, want %q", got, "chunk-0\n")
	}

	// Subsequent writes must pass through immediately without waiting.
	if _, err := osync.Stdout().Write([]byte("chunk-1\n")); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "chunk-0\nchunk-1\n" {
		t.Fatalf("got %q, want %q", got, "chunk-0\nchunk-1\n")
	}
	if err := osync.Flush(); err != nil {
		t.Fatal(err)
	}
}

func TestOutputSyncMarkHeadersStartedCancelsGraceTimer(t *testing.T) {
	var out, errBuf lockedBuffer
	osync := NewOutputSync(&out, &errBuf, true)
	osync.grace = 15 * time.Millisecond

	if _, err := osync.Stdout().Write([]byte(`{"early":true}`)); err != nil {
		t.Fatal(err)
	}
	osync.MarkHeadersStarted()

	time.Sleep(45 * time.Millisecond)
	if got := out.String(); got != "" {
		t.Fatalf("expected stdout to stay buffered after MarkHeadersStarted, got %q", got)
	}

	if _, err := osync.Stderr().Write([]byte("HTTP/1.1 200 OK\r\n\r\n")); err != nil {
		t.Fatal(err)
	}
	osync.Release()
	if got := out.String(); got != `{"early":true}` {
		t.Fatalf("after Release, out = %q, want %q", got, `{"early":true}`)
	}
}

func TestOutputSyncRearmMultiTransfer(t *testing.T) {
	var combined lockedBuffer
	osync := NewOutputSync(&combined, &combined, true)

	hc := &HeaderCleaner{
		Out: &HeaderColorizer{
			Out:    osync.Stderr(),
			Scheme: DefaultColorScheme,
		},
		Verbose:         true,
		OnTransferStart: osync.Rearm,
		OnHeadersStart:  osync.MarkHeadersStarted,
		OnHeadersDone:   osync.Release,
	}
	jsonOut := &JSON{
		Out:    osync.Stdout(),
		Scheme: DefaultColorScheme,
	}

	// Transfer 1: body arrives before headers finish.
	if _, err := jsonOut.Write([]byte(`{"transfer":1}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := hc.Write([]byte("> GET /one HTTP/1.1\r\n> \r\n< HTTP/1.1 200 OK\r\n< X-T: 1\r\n< \r\n")); err != nil {
		t.Fatal(err)
	}

	// Transfer 2: HeaderCleaner re-arms on > GET /two, so body 2 also waits for headers 2.
	if _, err := hc.Write([]byte("* Connection #0 left intact\n> GET /two HTTP/1.1\r\n> \r\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := jsonOut.Write([]byte(`{"transfer":2}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := hc.Write([]byte("< HTTP/1.1 200 OK\r\n< X-T: 2\r\n< \r\n")); err != nil {
		t.Fatal(err)
	}
	if err := osync.Flush(); err != nil {
		t.Fatal(err)
	}

	ansiCSI := regexp.MustCompile(`\x1b\[[0-9;]*m`)
	stripped := ansiCSI.ReplaceAllString(combined.String(), "")
	idxH1 := strings.Index(stripped, "X-T: 1")
	idxB1 := strings.Index(stripped, `"transfer": 1`)
	idxH2 := strings.Index(stripped, "X-T: 2")
	idxB2 := strings.Index(stripped, `"transfer": 2`)
	if idxH1 == -1 || idxB1 == -1 || idxH2 == -1 || idxB2 == -1 {
		t.Fatalf("missing sections:\n%s", stripped)
	}
	if !(idxH1 < idxB1 && idxB1 < idxH2 && idxH2 < idxB2) {
		t.Fatalf("unexpected ordering: H1=%d B1=%d H2=%d B2=%d\n%s", idxH1, idxB1, idxH2, idxB2, stripped)
	}
}

func TestOutputSyncRearmNoopWhenUnbuffered(t *testing.T) {
	var out, errBuf bytes.Buffer
	osync := NewOutputSync(&out, &errBuf, false)
	osync.Rearm()
	if _, err := osync.Stdout().Write([]byte("immediate")); err != nil {
		t.Fatal(err)
	}
	if out.String() != "immediate" {
		t.Fatalf("got %q, want %q", out.String(), "immediate")
	}
}
