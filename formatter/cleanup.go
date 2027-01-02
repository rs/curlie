package formatter

import (
	"bytes"
	"io"
)

// HeaderCleaner removes > and < from curl --verbose output.
type HeaderCleaner struct {
	Out io.Writer

	// Verbose removes the request headers part of the output as well as the lines
	// starting with * if set to false.
	Verbose bool

	// Post is inserted after the request headers.
	Post *bytes.Buffer

	// FollowRedirects indicates whether curl may follow redirects (e.g. -L),
	// so 3xx redirect responses with a Location header are treated as interim
	// until the final response header block completes.
	FollowRedirects bool

	// OnTransferStart is called when a new request or response transfer begins
	// after a previous response's headers have already completed (for example,
	// with curl --next or multiple URLs). Because curl writes stdout and stderr
	// to separate pipes with no cross-pipe barrier between transfers, transfer
	// rollover detection on stderr is best-effort relative to stdout pipe reads.
	OnTransferStart func()

	// OnHeadersStart is called when an HTTP response status line is seen for
	// the current transfer.
	OnHeadersStart func()

	// OnHeadersDone is called after the final response header block of a
	// transfer has been written to Out.
	OnHeadersDone func()

	buf           []byte
	line          []byte
	inRespHeaders bool
	respStatus    int
	respInterim   bool
	hasLocation   bool
	headersDone   bool
}

var (
	capath  = []byte("  CApath:")
	ccapath = []byte("*   CApath:")
)

func (c *HeaderCleaner) resetTransferState() {
	c.inRespHeaders = false
	c.respStatus = 0
	c.respInterim = false
	c.hasLocation = false
	c.headersDone = false
}

func (c *HeaderCleaner) Write(p []byte) (n int, err error) {
	n = len(p)
	cp := c.buf
	p = bytes.Replace(p, capath, ccapath, 1) // Fix curl misformatted line
	flushCP := func() error {
		if len(cp) == 0 {
			return nil
		}
		_, werr := c.Out.Write(cp)
		cp = cp[:0]
		return werr
	}
	for len(p) > 0 {
		idx := bytes.IndexByte(p, '\n')
		if idx == -1 {
			c.line = append(c.line, p...)
			break
		}
		c.line = append(c.line, p[:idx+1]...)
		p = p[idx+1:]
		ignore := false
		b, i := firstVisibleChar(c.line)
		switch b {
		case '>':
			if c.headersDone {
				if err = flushCP(); err != nil {
					c.line = c.line[:0]
					return
				}
				c.resetTransferState()
				if c.OnTransferStart != nil {
					c.OnTransferStart()
				}
			}
			if c.Verbose {
				c.line = c.line[i+2:]
			} else {
				ignore = true
			}
		case '<':
			c.line = c.line[i+2:]
			trimmed := bytes.TrimSpace(c.line)
			if c.headersDone {
				if status, interim, ok := parseHTTPStatus(trimmed); ok {
					if err = flushCP(); err != nil {
						c.line = c.line[:0]
						return
					}
					c.resetTransferState()
					if c.OnTransferStart != nil {
						c.OnTransferStart()
					}
					c.inRespHeaders = true
					c.respStatus = status
					c.respInterim = interim
					c.hasLocation = false
					if c.OnHeadersStart != nil {
						c.OnHeadersStart()
					}
				}
			} else {
				if status, interim, ok := parseHTTPStatus(trimmed); ok {
					c.inRespHeaders = true
					c.respStatus = status
					c.respInterim = interim
					c.hasLocation = false
					if c.OnHeadersStart != nil {
						c.OnHeadersStart()
					}
				} else if c.inRespHeaders {
					if len(trimmed) == 0 {
						c.inRespHeaders = false
						if !c.respInterim && !(c.FollowRedirects && isRedirectStatus(c.respStatus) && c.hasLocation) {
							c.headersDone = true
							cp = append(cp, c.line...)
							c.line = c.line[:0]
							if err = flushCP(); err != nil {
								return
							}
							if c.OnHeadersDone != nil {
								c.OnHeadersDone()
							}
							continue
						}
					} else if hasASCIIPrefixFold(trimmed, "location:") {
						c.hasLocation = true
					}
				}
			}
		case '}', '{':
			ignore = true
			if c.Verbose && c.Post != nil {
				cp = append(append(cp, bytes.TrimSpace(c.Post.Bytes())...), '\n', '\n')
				c.Post = nil
			}
		case '*':
			if !c.Verbose {
				ignore = true
			}
		}
		if !ignore {
			cp = append(cp, c.line...)
		}
		c.line = c.line[:0]
	}
	if err = flushCP(); err != nil {
		return
	}
	return
}

func parseHTTPStatus(line []byte) (status int, interim, ok bool) {
	if !bytes.HasPrefix(line, []byte("HTTP/")) {
		return 0, false, false
	}
	i := bytes.IndexByte(line, ' ')
	if i == -1 {
		return 0, false, false
	}
	rest := bytes.TrimLeft(line[i+1:], " \t")
	if len(rest) < 3 {
		return 0, false, false
	}
	for j := 0; j < 3; j++ {
		if rest[j] < '0' || rest[j] > '9' {
			return 0, false, false
		}
	}
	if len(rest) > 3 && rest[3] != ' ' && rest[3] != '\t' {
		return 0, false, false
	}
	status = int(rest[0]-'0')*100 + int(rest[1]-'0')*10 + int(rest[2]-'0')
	if status >= 100 && status < 200 && status != 101 {
		interim = true
	} else if status == 200 && bytes.EqualFold(bytes.TrimSpace(rest[3:]), []byte("connection established")) {
		interim = true
	}
	return status, interim, true
}

func isRedirectStatus(status int) bool {
	switch status {
	case 301, 302, 303, 307, 308:
		return true
	default:
		return false
	}
}

func hasASCIIPrefixFold(b []byte, prefix string) bool {
	if len(b) < len(prefix) {
		return false
	}
	return bytes.EqualFold(b[:len(prefix)], []byte(prefix))
}

var colorEscape = []byte("\x1b[")

func firstVisibleChar(b []byte) (byte, int) {
	if bytes.HasPrefix(b, colorEscape) {
		if idx := bytes.IndexByte(b, 'm'); idx != -1 {
			if idx < len(b) {
				return b[idx+1], idx + 1
			} else {
				return 0, -1
			}
		}
	}
	return b[0], 0
}
