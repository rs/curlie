package args

import (
	"encoding/json"
	"strings"
	"testing"
)

func jsonBody(t *testing.T, args ...string) string {
	t.Helper()
	opts := parseFancyArgs(append([]string{"POST", "https://example.test"}, args...), PostModeJSON)
	for i := 0; i+1 < len(opts); i++ {
		if opts[i] == "-d" {
			return opts[i+1]
		}
	}
	t.Fatalf("no JSON body in %v", opts)
	return ""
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
	body := jsonBody(t, `object[\1]=stringified`, `array[1]=indexed`, `name[value]:=411`, "name[value]=string")
	if !strings.Contains(body, `"1":"stringified"`) && !strings.Contains(body, `"1": "stringified"`) {
		t.Fatalf("escaped index was not an object key: %s", body)
	}
	var got map[string]interface{}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	if got["name"].(map[string]interface{})["value"] != "string" {
		t.Fatalf("override = %#v", got["name"])
	}
	array := got["array"].([]interface{})
	if len(array) != 2 || array[0] != nil || array[1] != "indexed" {
		t.Fatalf("array = %#v", array)
	}
}

func TestNestedJSONMalformedStaysLiteral(t *testing.T) {
	body := jsonBody(t, "plain=value", "tables[]=users", "broken[open=value", "array[]:=1", "array[key]:=3")
	var got map[string]interface{}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	if got["plain"] != "value" {
		t.Fatalf("flat key changed: %#v", got["plain"])
	}
	if _, ok := got["tables"].([]interface{}); !ok {
		t.Fatalf("append = %#v", got["tables"])
	}
	if got["broken[open"] != "value" {
		t.Fatalf("unclosed bracket was parsed: %#v", got)
	}
	if got["array[key]"] != 3.0 {
		t.Fatalf("type mismatch was forced into the array: %#v", got["array"])
	}
}

func TestNestedJSONFormModeIsUnchanged(t *testing.T) {
	opts := parseFancyArgs([]string{"POST", "https://example.test", "search[type]=id"}, PostModeFORM)
	joined := strings.Join(opts, " ")
	if !strings.Contains(joined, "-F search[type]=id") {
		t.Fatalf("form field was rewritten: %v", opts)
	}
	if strings.Contains(joined, "-d") {
		t.Fatalf("form mode produced a JSON body: %v", opts)
	}
}
