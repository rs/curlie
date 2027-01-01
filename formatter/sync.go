package formatter

import (
	"bytes"
	"io"
	"os"
	"reflect"
	"sync"
	"time"
)

const (
	defaultMaxPendingStdout = 1 << 20 // 1 MiB
	defaultReleaseGrace     = 100 * time.Millisecond
)

// OutputSync coordinates concurrent writes to stdout and stderr when both
// streams share the same underlying destination (such as a terminal or a
// combined shell redirection like `> out 2>&1`).
//
// In shared-destination mode, write calls are serialized so stdout and stderr
// never interleave mid-write, and stdout is optionally buffered until Release
// or Flush is called (for example, after response headers finish writing to
// stderr). If buffered stdout does not see response headers begin within a
// short grace window, buffering releases automatically so streaming is
// preserved when headers are suppressed (for example via curl config).
//
// When stdout and stderr point to separate destinations (such as `> body 2>
// headers` or independent pipes), OutputSync leaves both streams completely
// independent: no shared mutex is held across writes and stdout is never
// buffered waiting on stderr, so backpressure on one stream never blocks
// delivery on the other.
//
// Multi-transfer ordering (--next / multiple URLs) in shared-destination mode
// is best-effort: curl writes stdout and stderr to separate OS pipes without a
// cross-pipe barrier between transfers, so pipe scheduling across back-to-back
// transfers can deliver a new transfer's stderr marker slightly before or after
// the preceding transfer's trailing stdout bytes.
type OutputSync struct {
	rawOut      io.Writer
	rawErr      io.Writer
	shared      bool
	mu          sync.Mutex
	pending     bytes.Buffer
	maxBuf      int
	grace       time.Duration
	canBuffer   bool
	buffering   bool
	headersSeen bool
	gen         uint64
	timer       *time.Timer
	outErr      error
}

// NewOutputSync creates a coordinator for stdout and stderr. When stdout and
// stderr share the same destination and bufferStdout is true, writes to
// Stdout() are buffered (up to a bounded cap) until Release(), Rearm()
// rollover, grace-timer expiry, or Flush() is called. When stdout and stderr
// target separate destinations, both streams remain unbuffered and independent.
func NewOutputSync(stdout, stderr io.Writer, bufferStdout bool) *OutputSync {
	return newOutputSync(stdout, stderr, bufferStdout, sameDestination(stdout, stderr))
}

func newOutputSync(stdout, stderr io.Writer, bufferStdout, shared bool) *OutputSync {
	if !shared {
		bufferStdout = false
	}
	return &OutputSync{
		rawOut:    stdout,
		rawErr:    stderr,
		shared:    shared,
		maxBuf:    defaultMaxPendingStdout,
		grace:     defaultReleaseGrace,
		canBuffer: bufferStdout,
		buffering: bufferStdout,
	}
}

func sameDestination(stdout, stderr io.Writer) bool {
	if stdout == nil || stderr == nil {
		return false
	}
	if outFile, ok := stdout.(*os.File); ok {
		errFile, ok := stderr.(*os.File)
		if !ok {
			return false
		}
		if outFile == errFile {
			return true
		}
		outInfo, outErr := outFile.Stat()
		errInfo, errErr := errFile.Stat()
		if outErr == nil && errErr == nil {
			return os.SameFile(outInfo, errInfo)
		}
		return false
	}
	if _, ok := stderr.(*os.File); ok {
		return false
	}
	outVal := reflect.ValueOf(stdout)
	errVal := reflect.ValueOf(stderr)
	if outVal.Type() != errVal.Type() {
		return false
	}
	if outVal.Kind() == reflect.Ptr {
		return outVal.Pointer() == errVal.Pointer()
	}
	if outVal.Kind() == reflect.Struct && outVal.NumField() == 0 {
		return true
	}
	return false
}

// Stdout returns an io.Writer for stdout. When stdout and stderr share a
// destination, writes are coordinated with Stderr(); otherwise stdout writes
// directly to the underlying writer with no shared locking or buffering.
func (s *OutputSync) Stdout() io.Writer {
	if !s.shared {
		return s.rawOut
	}
	return syncStdoutWriter{s: s}
}

// Stderr returns an io.Writer for stderr. When stdout and stderr share a
// destination, writes are coordinated with Stdout(); otherwise stderr writes
// directly to the underlying writer with no shared locking.
func (s *OutputSync) Stderr() io.Writer {
	if !s.shared {
		return s.rawErr
	}
	return syncStderrWriter{s: s}
}

// MarkHeadersStarted notes that HTTP response headers have started arriving on
// stderr for the current transfer, cancelling the no-headers grace timer so
// buffered stdout waits for the header block to finish.
func (s *OutputSync) MarkHeadersStarted() {
	if !s.shared {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.buffering {
		return
	}
	s.headersSeen = true
	s.stopTimerLocked()
}

// Rearm re-enables stdout buffering for a subsequent transfer (such as with
// curl --next) when OutputSync was created in shared-destination mode with
// bufferStdout=true. Ordering across consecutive transfers is best-effort
// because curl writes stdout and stderr to separate OS pipes.
func (s *OutputSync) Rearm() {
	if !s.shared {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.canBuffer || s.outErr != nil {
		return
	}
	s.stopTimerLocked()
	if s.pending.Len() > 0 {
		_ = s.flushLocked()
		if s.outErr != nil {
			s.buffering = false
			s.gen++
			return
		}
	}
	s.gen++
	s.buffering = true
	s.headersSeen = false
}

// Release flushes any buffered stdout output and switches stdout to direct
// synchronized pass-through. It is safe to call concurrently and multiple times.
func (s *OutputSync) Release() {
	if !s.shared {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopTimerLocked()
	s.headersSeen = false
	if !s.buffering {
		return
	}
	_ = s.flushLocked()
	s.buffering = false
	s.gen++
}

// Flush flushes any remaining buffered stdout output and disables buffering.
// Any write error encountered during Release or Flush is returned.
func (s *OutputSync) Flush() error {
	if !s.shared {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopTimerLocked()
	s.headersSeen = false
	s.buffering = false
	s.gen++
	return s.flushLocked()
}

func (s *OutputSync) releaseGen(gen uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.buffering || s.gen != gen || s.headersSeen {
		return
	}
	s.timer = nil
	_ = s.flushLocked()
	s.buffering = false
	s.gen++
}

func (s *OutputSync) stopTimerLocked() {
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
}

func (s *OutputSync) writeStdout(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.outErr != nil {
		return 0, s.outErr
	}
	if s.buffering {
		if s.pending.Len()+len(p) <= s.maxBuf {
			s.pending.Write(p)
			if s.timer == nil && !s.headersSeen && s.grace > 0 {
				gen := s.gen
				s.timer = time.AfterFunc(s.grace, func() {
					s.releaseGen(gen)
				})
			}
			return len(p), nil
		}
		// Spill over to direct pass-through if the cap is reached so large or
		// non-HTTP streams never block or grow memory without bound.
		s.stopTimerLocked()
		if err := s.flushLocked(); err != nil {
			return 0, err
		}
		s.buffering = false
		s.gen++
	}
	n, err := s.rawOut.Write(p)
	if err != nil {
		s.outErr = err
	}
	return n, err
}

func (s *OutputSync) writeStderr(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rawErr.Write(p)
}

func (s *OutputSync) flushLocked() error {
	if s.outErr != nil {
		return s.outErr
	}
	if s.pending.Len() == 0 {
		return nil
	}
	b := s.pending.Bytes()
	for len(b) > 0 {
		n, err := s.rawOut.Write(b)
		if err != nil {
			s.outErr = err
			s.pending = bytes.Buffer{}
			return err
		}
		if n == 0 {
			s.outErr = io.ErrShortWrite
			s.pending = bytes.Buffer{}
			return io.ErrShortWrite
		}
		b = b[n:]
	}
	s.pending = bytes.Buffer{}
	return nil
}

type syncStdoutWriter struct {
	s *OutputSync
}

func (w syncStdoutWriter) Write(p []byte) (int, error) {
	return w.s.writeStdout(p)
}

type syncStderrWriter struct {
	s *OutputSync
}

func (w syncStderrWriter) Write(p []byte) (int, error) {
	return w.s.writeStderr(p)
}
