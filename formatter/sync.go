package formatter

import (
	"bytes"
	"io"
	"sync"
	"time"
)

const (
	defaultMaxPendingStdout = 1 << 20 // 1 MiB
	defaultReleaseGrace     = 100 * time.Millisecond
)

// OutputSync coordinates concurrent writes to stdout and stderr so that
// write calls never interleave mid-write, and optionally buffers stdout until
// Release or Flush is called (for example, after response headers finish
// writing to stderr). If buffered stdout does not see response headers begin
// within a short grace window, buffering releases automatically so streaming
// is preserved when headers are suppressed (for example via curl config).
type OutputSync struct {
	mu          sync.Mutex
	rawOut      io.Writer
	rawErr      io.Writer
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

// NewOutputSync creates a coordinator for stdout and stderr. If bufferStdout
// is true, writes to Stdout() are buffered (up to a bounded cap) until
// Release(), Rearm() rollover, grace-timer expiry, or Flush() is called.
func NewOutputSync(stdout, stderr io.Writer, bufferStdout bool) *OutputSync {
	return &OutputSync{
		rawOut:    stdout,
		rawErr:    stderr,
		maxBuf:    defaultMaxPendingStdout,
		grace:     defaultReleaseGrace,
		canBuffer: bufferStdout,
		buffering: bufferStdout,
	}
}

// Stdout returns an io.Writer synchronized with Stderr().
func (s *OutputSync) Stdout() io.Writer {
	return syncStdoutWriter{s: s}
}

// Stderr returns an io.Writer synchronized with Stdout().
func (s *OutputSync) Stderr() io.Writer {
	return syncStderrWriter{s: s}
}

// MarkHeadersStarted notes that HTTP response headers have started arriving on
// stderr for the current transfer, cancelling the no-headers grace timer so
// buffered stdout waits for the header block to finish.
func (s *OutputSync) MarkHeadersStarted() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.buffering {
		return
	}
	s.headersSeen = true
	s.stopTimerLocked()
}

// Rearm re-enables stdout buffering for a subsequent transfer (such as with
// curl --next) when OutputSync was created with bufferStdout=true.
func (s *OutputSync) Rearm() {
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
