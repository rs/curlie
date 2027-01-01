package args

import (
	"testing"
)

func TestParse(t *testing.T) {
	expected := []string{"example.com"}
	parseAndCompare(t, []string{"curlie", "example.com"}, expected)
}

func TestParseQueryBeforeFragment(t *testing.T) {
	parseAndCompare(t,
		[]string{"curlie", "example.com/items#tab?view=all", "q==red blue"},
		[]string{"example.com/items?q=red+blue#tab?view=all"})
	parseAndCompare(t,
		[]string{"curlie", "https://example.com/items?page=2#top", "tag==a", "tag==b"},
		[]string{"https://example.com/items?page=2&tag=a&tag=b#top"})
}

func TestParsePost(t *testing.T) {
	expected := []string{"-X", "POST", "example.com"}
	parseAndCompare(t, []string{"curlie", "post", "example.com"}, expected)
}

func TestParseHead(t *testing.T) {
	expected := []string{"-I", "example.com"}
	parseAndCompare(t, []string{"curlie", "head", "example.com"}, expected)
}

func parseAndCompare(t *testing.T, args, expected []string) {
	opts := Parse(args)
	if !compareStrings(opts, expected) {
		t.Errorf("Expecting %v, but got %v for %v", expected, opts, args)
	}

}

func compareStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i, v := range a {
		if b[i] != v {
			return false
		}
	}
	return true
}
