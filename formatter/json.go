package formatter

import (
	"io"
)

// JSON is a writer that formats/colorizes JSON without decoding it.
// Formatting is disabled unless the stream starts with { or [.
type JSON struct {
	Out       io.Writer
	Scheme    ColorScheme
	inited    bool
	disabled  bool
	last      byte
	lastQuote byte
	isValue   bool
	level     int
	buf       []byte
}

var indent = []byte(`    `)

// Stop pretty-printing deeper than this so pathological nesting stays O(n).
const maxIndentLevel = 64

func appendIndent(dst []byte, level int) []byte {
	for i := 0; i < level; i++ {
		dst = append(dst, indent...)
	}
	return dst
}

func (j *JSON) Write(p []byte) (n int, err error) {
	if !j.inited && len(p) > 0 {
		j.disabled = (p[0] != '{' && p[0] != '[')
		j.inited = true
	}
	if j.disabled {
		return j.Out.Write(p)
	}
	cs := j.Scheme
	cp := j.buf
loop:
	for i := 0; i < len(p); i++ {
		b := p[i]
		if j.last == '\\' {
			cp = append(cp, b)
			// An escaped backslash doesn't escape the next character.
			j.last = 0
			continue
		}
		if j.level == 0 && b != '{' && b != '[' {
			switch b {
			case ' ', '\t', '\r', '\n':
				continue
			default:
				// Stop formatting once non-JSON trailing text (e.g. curl --write-out) begins.
				j.disabled = true
				cp = append(cp, p[i:]...)
				break loop
			}
		}
		switch b {
		case '\'', '"':
			switch j.lastQuote {
			case 0:
				j.lastQuote = b
				c := cs.Field
				if j.isValue {
					c = cs.Value
				}
				cp = append(cp, c...)
			case b:
				j.lastQuote = 0
			}
			// A quote that doesn't match the opening quote is part of the string.
			cp = append(cp, b)
			continue
		default:
			if j.lastQuote != 0 {
				cp = append(cp, b)
				j.last = b
				continue
			}
		}
		switch b {
		case ' ', '\t', '\r', '\n':
			// Skip spaces outside of quoted areas.
			continue
		case '{', '[':
			j.isValue = false
			j.level++
			cp = append(append(cp, cs.Default...), b)
			if j.level <= maxIndentLevel {
				cp = append(cp, '\n')
				cp = appendIndent(cp, j.level)
			}
		case '}', ']':
			if j.level <= maxIndentLevel {
				cp = append(cp, '\n')
				cp = appendIndent(cp, j.level-1)
			}
			j.level--
			if j.level < 0 {
				j.level = 0
			}
			cp = append(append(cp, cs.Default...), b)
			if (p[0] != '}' && p[0] != ']') && j.level == 0 {
				// Add a return after the outer closing brace.
				// If cs is zero that means color is disabled, so only append '\n'
				// else append '\n' and ResetColor.
				if cs.IsZero() {
					cp = append(cp, '\n')
				} else {
					cp = append(append(cp, '\n'), cs.Color(ResetColor)...)
				}

			}
		case ':':
			j.isValue = true
			cp = append(append(cp, cs.Default...), b, ' ')
		case ',':
			j.isValue = false
			cp = append(append(cp, cs.Default...), b)
			if j.level <= maxIndentLevel {
				cp = append(cp, '\n')
				cp = appendIndent(cp, j.level)
			}
		default:
			if j.last == ':' {
				switch b {
				case 'n', 't', 'f':
					// null, true, false
					cp = append(cp, cs.Literal...)
				default:
					// unquoted values like numbers
					cp = append(cp, cs.Value...)
				}
			}
			cp = append(cp, b)
		}
		j.last = b
	}
	n, err = j.Out.Write(cp)
	if err != nil || n != len(cp) {
		return
	}
	return len(p), nil
}
