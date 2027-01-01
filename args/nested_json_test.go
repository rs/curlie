package args

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func jsonBody(t *testing.T, args ...string) string {
	t.Helper()
	opts, err := parseFancyArgs(append([]string{"POST", "https://example.test"}, args...), PostModeJSON)
	if err != nil {
		t.Fatalf("unexpected error for %v: %v", args, err)
	}
	for i := 0; i+1 < len(opts); i++ {
		if opts[i] == "-d" {
			return opts[i+1]
		}
	}
	t.Fatalf("no JSON body in %v", opts)
	return ""
}

func jsonErr(t *testing.T, args ...string) error {
	t.Helper()
	_, err := parseFancyArgs(append([]string{"POST", "https://example.test"}, args...), PostModeJSON)
	if err == nil {
		t.Fatalf("expected error for %v, got nil", args)
	}
	return err
}

func TestNestedJSONFields(t *testing.T) {
	body := jsonBody(t,
		"category=tools",
		"search[type]=id",
		"search[id]:=1",
		"search[keywords][]=APIs",
		"search[keywords][]=CLI",
		"flags[]:=true",
		"flags[]:=false",
	)
	var got map[string]interface{}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	search := got["search"].(map[string]interface{})
	if search["type"] != "id" || search["id"] != 1.0 {
		t.Fatalf("search = %#v", search)
	}
	keywords := search["keywords"].([]interface{})
	if len(keywords) != 2 || keywords[0] != "APIs" || keywords[1] != "CLI" {
		t.Fatalf("keywords = %#v", keywords)
	}
	flags := got["flags"].([]interface{})
	if len(flags) != 2 || flags[0] != true || flags[1] != false {
		t.Fatalf("flags = %#v", flags)
	}
	if got["category"] != "tools" {
		t.Fatalf("flat field = %#v", got["category"])
	}
}

func TestNestedJSONFlatKeyAndRawJSONPreserved(t *testing.T) {
	body := jsonBody(t,
		`plain=value`,
		`path=a\b`,
		`win\key=backslash`,
		`num:=42`,
		`raw:=not-json`,
	)
	var got map[string]interface{}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	if got["plain"] != "value" || got["path"] != `a\b` || got[`win\key`] != "backslash" {
		t.Fatalf("flat keys changed: %#v", got)
	}
	if got["num"] != 42.0 || got["raw"] != "not-json" {
		t.Fatalf("raw JSON behavior changed: %#v", got)
	}
}

func TestNestedJSONIndexAndHoles(t *testing.T) {
	body := jsonBody(t, "items[1]=second", "items[0]=first", "items[3]=fourth")
	var got map[string]interface{}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	items := got["items"].([]interface{})
	if len(items) != 4 || items[0] != "first" || items[1] != "second" || items[2] != nil || items[3] != "fourth" {
		t.Fatalf("items = %#v", items)
	}
}

func TestNestedJSONTopLevelArray(t *testing.T) {
	body := jsonBody(t, "[0][name]=terminal", "[1][name]=desktop", "[][name]=web")
	var got []interface{}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(body, err)
	}
	if len(got) != 3 {
		t.Fatalf("top-level array = %#v", got)
	}
	if got[2].(map[string]interface{})["name"] != "web" {
		t.Fatalf("appended item = %#v", got[2])
	}
}

func TestNestedJSONEscapesAndRawOverride(t *testing.T) {
	body := jsonBody(t,
		`object[\1]=stringified`,
		`object[a\[b\]]=nested`,
		`top\[bracket\]=literal`,
		`array[1]=indexed`,
		`name[value]:=411`,
		"name[value]=string",
	)
	var got map[string]interface{}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	obj := got["object"].(map[string]interface{})
	if obj["1"] != "stringified" {
		t.Fatalf("escaped index was not an object key: %#v", obj)
	}
	if obj["a[b]"] != "nested" {
		t.Fatalf("escaped nested brackets were not literal: %#v", obj)
	}
	if got["top[bracket]"] != "literal" {
		t.Fatalf("escaped top-level brackets were not literal: %#v", got)
	}
	if got["name"].(map[string]interface{})["value"] != "string" {
		t.Fatalf("override = %#v", got["name"])
	}
	array := got["array"].([]interface{})
	if len(array) != 2 || array[0] != nil || array[1] != "indexed" {
		t.Fatalf("array = %#v", array)
	}
}

func TestNestedJSONErrors(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"unclosed bracket", []string{"broken[open=value"}, "unclosed"},
		{"unmatched closing bracket", []string{"broken]close=value"}, "unmatched"},
		{"nested opening bracket", []string{"a[[b]]=value"}, "nested"},
		{"text between brackets", []string{"a[b]c[d]=value"}, "unexpected text"},
		{"trailing text after bracket", []string{"a[b]c=value"}, "unexpected text"},
		{"escaped open unescaped close", []string{`a\[b]=value`}, "unmatched"},
		{"unescaped open escaped close", []string{`a[b\]=value`}, "unclosed"},
		{"trailing escape", []string{`a[b]\=value`}, "trailing escape"},
		{"root array then flat field", []string{"[0]=first", "flat=second"}, "array"},
		{"object then root array", []string{"flat=first", "[0]=second"}, "object"},
		{"array then object key", []string{"array[]=1", "array[key]:=3"}, "array"},
		{"object then array index", []string{"obj[key]=1", "obj[0]=2"}, "object"},
		{"scalar then nested key", []string{"scalar=1", "scalar[key]=2"}, "string"},
		{"overflow array index", []string{"items[99999999999999999999999]=x"}, "invalid array index"},
		{"oversized sparse array", []string{fmt.Sprintf("items[%d]=x", maxJSONArrayLength)}, "maximum length"},
		{"exceeds max depth", []string{"a" + strings.Repeat("[b]", maxJSONPathDepth) + "=x"}, "maximum depth"},
		{"exceeds max body size", []string{"big=" + strings.Repeat("a", maxJSONBodySize)}, "maximum"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := jsonErr(t, tc.args...)
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.want)
			}
		})
	}
}

func TestNestedJSONFormModeIsUnchanged(t *testing.T) {
	opts, err := parseFancyArgs([]string{"POST", "https://example.test", "search[type]=id"}, PostModeFORM)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	joined := strings.Join(opts, " ")
	if !strings.Contains(joined, "-F search[type]=id") {
		t.Fatalf("form field was rewritten: %v", opts)
	}
	if strings.Contains(joined, "-d") {
		t.Fatalf("form mode produced a JSON body: %v", opts)
	}
}
