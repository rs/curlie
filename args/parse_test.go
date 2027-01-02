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

func TestOptsBool(t *testing.T) {
	tests := []struct {
		name string
		argv []string
		on   []string
		off  []string
		want bool
	}{
		{
			name: "short_then_negated_long",
			argv: []string{"curlie", "-v", "--no-verbose", "example.com"},
			on:   []string{"v", "verbose"},
			off:  []string{"no-verbose"},
			want: false,
		},
		{
			name: "negated_long_then_short",
			argv: []string{"curlie", "--no-verbose", "-v", "example.com"},
			on:   []string{"v", "verbose"},
			off:  []string{"no-verbose"},
			want: true,
		},
		{
			name: "no_buffer_then_buffer",
			argv: []string{"curlie", "-N", "--buffer", "example.com"},
			on:   []string{"N", "no-buffer"},
			off:  []string{"buffer"},
			want: false,
		},
		{
			name: "silent_then_no_silent",
			argv: []string{"curlie", "-s", "--no-silent", "example.com"},
			on:   []string{"s", "silent"},
			off:  []string{"no-silent"},
			want: false,
		},
		{
			name: "value_argument_not_treated_as_flag",
			argv: []string{"curlie", "-v", "-d", "--no-verbose", "example.com"},
			on:   []string{"v", "verbose"},
			off:  []string{"no-verbose"},
			want: true,
		},
		{
			name: "long_value_argument_not_treated_as_flag",
			argv: []string{"curlie", "--header", "-v", "example.com"},
			on:   []string{"v", "verbose"},
			off:  []string{"no-verbose"},
			want: false,
		},
		{
			name: "short_parallel",
			argv: []string{"curlie", "-vZ", "example.com"},
			on:   []string{"Z", "parallel"},
			off:  []string{"no-parallel"},
			want: true,
		},
		{
			name: "parallel_then_no_parallel",
			argv: []string{"curlie", "--parallel", "--no-parallel", "example.com"},
			on:   []string{"Z", "parallel"},
			off:  []string{"no-parallel"},
			want: false,
		},
		{
			name: "no_parallel_then_parallel",
			argv: []string{"curlie", "--no-parallel", "--parallel", "example.com"},
			on:   []string{"Z", "parallel"},
			off:  []string{"no-parallel"},
			want: true,
		},
		{
			name: "parallel_aux_flags_alone_do_not_enable_parallel",
			argv: []string{"curlie", "--parallel-immediate", "--parallel-max", "4", "example.com"},
			on:   []string{"Z", "parallel"},
			off:  []string{"no-parallel"},
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			opts := Parse(tc.argv)
			if got := opts.Bool(tc.on, tc.off); got != tc.want {
				t.Fatalf("opts=%v Bool(%v, %v) = %t, want %t", opts, tc.on, tc.off, got, tc.want)
			}
		})
	}
}
