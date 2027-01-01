package args

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type argType int

const (
	unknownArg argType = iota
	headerArg
	paramArg
	fieldArg
	jsonArg
)

type PostMode int

const (
	PostModeJSON PostMode = iota + 1
	PostModeFORM
)

func parseFancyArgs(args []string, postMode PostMode) (opts Opts, err error) {
	if len(args) == 0 {
		return opts, nil
	}
	method := strings.ToUpper(args[0])
	switch method {
	case "GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "TRACE":
		opts = append(opts, "-X", method)
		args = args[1:]
	case "HEAD":
		opts = append(opts, "-I")
		args = args[1:]
	}
	if len(args) == 0 {
		return opts, nil
	}
	url := args[0]
	var data interface{}
	for _, arg := range args[1:] {
		typ, name, value := parseArg(arg)
		switch typ {
		case headerArg:
			opts = append(opts, "-H", name+":"+value)
		case paramArg:
			url = appendURLParam(url, name, value)
		case fieldArg:
			if postMode == PostModeFORM {
				opts = append(opts, "-F", name+"="+value)
				continue
			}
			data, err = assignJSONField(data, name, value)
			if err != nil {
				return nil, err
			}
		case jsonArg:
			var v interface{}
			if json.Unmarshal([]byte(value), &v) != nil {
				v = value
			}
			data, err = assignJSONField(data, name, v)
			if err != nil {
				return nil, err
			}
		default:
			opts = append(opts, arg)
		}
	}
	if data != nil {
		j, marshalErr := json.Marshal(data)
		if marshalErr != nil {
			return nil, fmt.Errorf("encode JSON payload: %w", marshalErr)
		}
		if len(j) > maxJSONBodySize {
			return nil, fmt.Errorf("JSON payload size %d exceeds maximum %d bytes", len(j), maxJSONBodySize)
		}
		opts = append(opts, "-d", string(j))
	}
	opts = append(opts, normalizeURL(url))
	return opts, nil
}

func normalizeURL(u string) string {
	// If scheme is omitted, use http:
	noScheme := false
	if !strings.HasPrefix(u, "http") {
		if strings.HasPrefix(u, "//") {
			u = "http:" + u
		} else {
			u = "http://" + u
		}
		noScheme = true
	}
	pu, err := url.Parse(u)
	if err != nil {
		// Let curl report the invalid URL.
		return u
	}
	if pu.Host == ":" {
		pu.Host = "localhost"
	} else if pu.Host != "" && pu.Host[0] == ':' {
		// If :port is given with no hostname, add localhost
		pu.Host = "localhost" + pu.Host
	}
	nu := pu.String()
	if noScheme {
		// Remove the prefixed scheme added above so we let curl handle deal
		// with the default scheme (ie if --proto-default is used)
		nu = strings.TrimPrefix(nu, "http://")
	}
	return nu
}

func parseArg(arg string) (typ argType, name, value string) {
	for i := 0; i < len(arg); i++ {
		switch arg[i] {
		case ':':
			if i+1 < len(arg) && arg[i+1] == '=' {
				return jsonArg, arg[:i], arg[i+2:]
			}
			return headerArg, arg[:i], arg[i+1:]
		case '=':
			if i+1 < len(arg) && arg[i+1] == '=' {
				return paramArg, arg[:i], arg[i+2:]
			}
			return fieldArg, arg[:i], arg[i+1:]
		}
	}
	return
}

type jsonStepKind int

const (
	jsonKey jsonStepKind = iota
	jsonIndex
	jsonAppend
)

const (
	maxJSONPathDepth   = 32
	maxJSONArrayLength = 1024
	maxJSONBodySize    = 1 << 20 // 1 MiB
)

// jsonPath is one step of an HTTPie nested field path.
type jsonPath struct {
	kind  jsonStepKind
	index int
	key   string
}

// assignJSONField stores value at the HTTPie path in name
// (https://httpie.io/docs/cli/nested-json). A name without brackets stays a
// top-level field, so existing requests are unchanged. Escaped brackets stay
// literal in the resulting key. Malformed paths, out-of-bounds depths or array
// indices, and incompatible container types return an error.
func assignJSONField(root interface{}, name string, value interface{}) (interface{}, error) {
	path, err := parseJSONPath(name)
	if err != nil {
		return nil, err
	}
	return setJSONPath(root, path, value)
}

func jsonTypeName(v interface{}) string {
	switch v.(type) {
	case map[string]interface{}:
		return "object"
	case []interface{}:
		return "array"
	default:
		return fmt.Sprintf("%T", v)
	}
}

func setJSONPath(current interface{}, path []jsonPath, value interface{}) (interface{}, error) {
	step := path[0]
	if step.kind != jsonKey {
		return setJSONIndex(current, step, path[1:], value)
	}
	object, ok := current.(map[string]interface{})
	if current == nil {
		object = map[string]interface{}{}
	} else if !ok {
		return nil, fmt.Errorf("cannot assign object key %q to %s", step.key, jsonTypeName(current))
	}
	child, err := assignJSONStep(object[step.key], path[1:], value)
	if err != nil {
		return nil, err
	}
	object[step.key] = child
	return object, nil
}

func setJSONIndex(current interface{}, step jsonPath, rest []jsonPath, value interface{}) (interface{}, error) {
	array, ok := current.([]interface{})
	if current == nil {
		array = []interface{}{}
	} else if !ok {
		return nil, fmt.Errorf("cannot assign array index to %s", jsonTypeName(current))
	}
	index := step.index
	if step.kind == jsonAppend {
		index = len(array)
	}
	if index >= maxJSONArrayLength {
		return nil, fmt.Errorf("array index %d exceeds maximum length %d", index, maxJSONArrayLength)
	}
	for len(array) <= index {
		array = append(array, nil)
	}
	child, err := assignJSONStep(array[index], rest, value)
	if err != nil {
		return nil, err
	}
	array[index] = child
	return array, nil
}

func assignJSONStep(current interface{}, rest []jsonPath, value interface{}) (interface{}, error) {
	if len(rest) == 0 {
		return value, nil
	}
	return setJSONPath(current, rest, value)
}

// parseJSONPath reads a bracket path. Plain names without brackets stay
// untouched. Backslash-escaped brackets and backslashes stay literal in the
// resulting key, and an escaped integer inside brackets is an object key rather
// than an array index. Malformed bracket sequences return an error.
func parseJSONPath(name string) ([]jsonPath, error) {
	if !strings.ContainsAny(name, "[]") {
		return []jsonPath{{kind: jsonKey, key: name}}, nil
	}
	var path []jsonPath
	var token strings.Builder
	escaped := false
	tokenEscaped := false
	brackets := false
	sawUnescapedBracket := false
	for i := 0; i < len(name); {
		r, size := utf8.DecodeRuneInString(name[i:])
		i += size
		if escaped {
			if brackets {
				tokenEscaped = true
			}
			token.WriteRune(r)
			escaped = false
			continue
		}
		switch r {
		case '\\':
			escaped = true
		case '[':
			if brackets {
				return nil, fmt.Errorf("malformed nested JSON path %q: nested '['", name)
			}
			if token.Len() > 0 {
				// Text between brackets is malformed, not a valid path.
				if len(path) > 0 {
					return nil, fmt.Errorf("malformed nested JSON path %q: unexpected text before '['", name)
				}
				path = append(path, jsonPath{kind: jsonKey, key: token.String()})
				if len(path) > maxJSONPathDepth {
					return nil, fmt.Errorf("nested JSON path %q exceeds maximum depth %d", name, maxJSONPathDepth)
				}
				token.Reset()
			}
			tokenEscaped = false
			brackets = true
			sawUnescapedBracket = true
		case ']':
			if !brackets {
				return nil, fmt.Errorf("malformed nested JSON path %q: unmatched ']'", name)
			}
			step, err := pathStep(name, token.String(), tokenEscaped)
			if err != nil {
				return nil, err
			}
			path = append(path, step)
			if len(path) > maxJSONPathDepth {
				return nil, fmt.Errorf("nested JSON path %q exceeds maximum depth %d", name, maxJSONPathDepth)
			}
			token.Reset()
			tokenEscaped = false
			brackets = false
		default:
			token.WriteRune(r)
		}
	}
	if escaped {
		return nil, fmt.Errorf("malformed nested JSON path %q: trailing escape", name)
	}
	if brackets {
		return nil, fmt.Errorf("malformed nested JSON path %q: unclosed '['", name)
	}
	if token.Len() > 0 {
		if !sawUnescapedBracket {
			// Only escaped brackets appeared (e.g. a\[b\] -> literal key a[b]).
			return []jsonPath{{kind: jsonKey, key: token.String()}}, nil
		}
		return nil, fmt.Errorf("malformed nested JSON path %q: unexpected text after ']'", name)
	}
	if len(path) == 0 {
		return nil, fmt.Errorf("malformed nested JSON path %q: empty path", name)
	}
	return path, nil
}

func pathStep(name, token string, escaped bool) (jsonPath, error) {
	if token == "" {
		return jsonPath{kind: jsonAppend}, nil
	}
	if !escaped && isArrayIndex(token) {
		index, err := strconv.Atoi(token)
		if err != nil || index < 0 {
			return jsonPath{}, fmt.Errorf("invalid array index %q in %q", token, name)
		}
		if index >= maxJSONArrayLength {
			return jsonPath{}, fmt.Errorf("array index %d in %q exceeds maximum length %d", index, name, maxJSONArrayLength)
		}
		return jsonPath{kind: jsonIndex, index: index}, nil
	}
	if strings.IndexFunc(token, unicode.IsControl) >= 0 {
		return jsonPath{}, fmt.Errorf("invalid control character in nested JSON path %q", name)
	}
	return jsonPath{kind: jsonKey, key: token}, nil
}

func isArrayIndex(token string) bool {
	if token == "" {
		return false
	}
	for _, r := range token {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func appendURLParam(u, name, value string) string {
	sep := "?"
	if strings.IndexByte(u, '?') != -1 {
		sep = "&"
	}
	return u + sep + url.QueryEscape(name) + "=" + url.QueryEscape(value)
}
