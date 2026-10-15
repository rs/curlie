package args

import (
	"encoding/json"
	"fmt"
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
	fileArg
)

type PostMode int

const (
	PostModeJSON PostMode = iota + 1
	PostModeFORM
)

func parseFancyArgs(args []string, postMode PostMode) (opts Opts, err error) {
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
	var files []string
	for _, arg := range args[1:] {
		typ, name, value := parseArg(arg)
		switch typ {
		case headerArg:
			opts = append(opts, "-H", name+":"+value)
		case paramArg:
			url = appendURLParam(url, name, value)
		case fieldArg:
			if postMode == PostModeFORM {
				opts = append(opts, "--form-string", name+"="+value)
			} else {
				data[name] = value
			}
		case fileArg:
			if postMode == PostModeFORM {
				// HTTPie file upload field: name@path[;type=mime]
				opts = append(opts, "-F", name+"=@"+value)
			} else {
				files = append(files, name)
			}
		case jsonArg:
			var v interface{}
			json.Unmarshal([]byte(value), &v)
			data[name] = v
		default:
			opts = append(opts, arg)
		}
	}
	if len(files) > 0 {
		return nil, fmt.Errorf("invalid file fields (perhaps you meant --form?): %s", strings.Join(files, ","))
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
		case '@':
			if i > 0 {
				return fileArg, arg[:i], arg[i+1:]
			}
		}
	}
	return
}

func appendURLParam(u, name, value string) string {
	sep := "?"
	if strings.IndexByte(u, '?') != -1 {
		sep = "&"
	}
	return u + sep + url.QueryEscape(name) + "=" + url.QueryEscape(value)
}
