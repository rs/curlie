package args

import (
	"encoding/json"
	"net/url"
	"strings"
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
	data := map[string]interface{}{}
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
			} else {
				setJSONData(data, name, value)
			}
		case jsonArg:
			var v interface{}
			json.Unmarshal([]byte(value), &v)
			setJSONData(data, name, v)
		default:
			opts = append(opts, arg)
		}
	}
	if len(data) > 0 {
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

// setJSONData stores value under name. Names ending with "[]" follow HTTPie
// array syntax: key[]=a key[]=b becomes {"key":["a","b"]}.
func setJSONData(data map[string]interface{}, name string, value interface{}) {
	if strings.HasSuffix(name, "[]") {
		key := name[:len(name)-2]
		if existing, ok := data[key]; ok {
			if arr, ok := existing.([]interface{}); ok {
				data[key] = append(arr, value)
				return
			}
		}
		data[key] = []interface{}{value}
		return
	}
	data[name] = value
}

func appendURLParam(u, name, value string) string {
	sep := "?"
	if strings.IndexByte(u, '?') != -1 {
		sep = "&"
	}
	return u + sep + url.QueryEscape(name) + "=" + url.QueryEscape(value)
}
