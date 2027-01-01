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

func parseFancyArgs(args []string, postMode PostMode) (opts Opts) {
	if len(args) == 0 {
		return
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
		return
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
			data = assignJSONField(data, name, value)
		case jsonArg:
			var v interface{}
			if json.Unmarshal([]byte(value), &v) != nil {
				v = value
			}
			data = assignJSONField(data, name, v)
		default:
			opts = append(opts, arg)
		}
	}
	if data != nil {
		j, _ := json.Marshal(data)
		opts = append(opts, "-d", string(j))
	}
	opts = append(opts, normalizeURL(url))
	return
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

// jsonPath is one step of an HTTPie nested field path.
type jsonPath struct {
	kind  jsonStepKind
	index int
	key   string
}

// assignJSONField stores value at the HTTPie path in name
// (https://httpie.io/docs/cli/nested-json). A name without brackets stays a
// top-level field, so existing requests are unchanged. A path that does not
// parse, or that asks an array for a key or an object for an index, is stored
// under the literal name instead of failing the request.
func assignJSONField(root interface{}, name string, value interface{}) interface{} {
	path, ok := parseJSONPath(name)
	if !ok {
		return setJSONKey(root, name, value)
	}
	next, err := setJSONPath(root, path, value)
	if err != nil {
		return setJSONKey(root, name, value)
	}
	return next
}

func setJSONKey(root interface{}, name string, value interface{}) interface{} {
	object, _ := root.(map[string]interface{})
	if object == nil {
		object = map[string]interface{}{}
	}
	object[name] = value
	return object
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
		return nil, fmt.Errorf("object expected")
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
		return nil, fmt.Errorf("array expected")
	}
	index := step.index
	if step.kind == jsonAppend {
		index = len(array)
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

// parseJSONPath reads a bracket path. Escaped brackets and backslashes are
// literal characters, and an escaped integer is an object key rather than an
// array index. ok is false when the brackets are not a path.
func parseJSONPath(name string) ([]jsonPath, bool) {
	var path []jsonPath
	var token strings.Builder
	escaped := false
	tokenEscaped := false
	brackets := false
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
			if token.Len() > 0 {
				// Text between brackets is a plain field name, not a path.
				if len(path) > 0 {
					return nil, false
				}
				path = append(path, jsonPath{kind: jsonKey, key: token.String()})
				token.Reset()
			}
			tokenEscaped = false
			brackets = true
		case ']':
			if !brackets {
				return nil, false
			}
			step, ok := pathStep(token.String(), tokenEscaped)
			if !ok {
				return nil, false
			}
			path = append(path, step)
			token.Reset()
			tokenEscaped = false
			brackets = false
		default:
			token.WriteRune(r)
		}
	}
	if escaped || brackets {
		return nil, false
	}
	if token.Len() > 0 {
		return nil, false
	}
	if len(path) == 0 {
		return nil, false
	}
	return path, true
}

func pathStep(token string, escaped bool) (jsonPath, bool) {
	if token == "" {
		return jsonPath{kind: jsonAppend}, true
	}
	if !escaped && isArrayIndex(token) {
		index, err := strconv.Atoi(token)
		if err != nil || index < 0 {
			return jsonPath{}, false
		}
		return jsonPath{kind: jsonIndex, index: index}, true
	}
	if strings.IndexFunc(token, unicode.IsControl) >= 0 {
		return jsonPath{}, false
	}
	return jsonPath{kind: jsonKey, key: token}, true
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
