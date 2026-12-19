package main

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/rs/curlie/args"
)

func TestDefaultMethodForName(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts args.Opts
		want args.Opts
	}{
		{"post", nil, args.Opts{"-X", "POST"}},
		{filepath.Join("bin", "put"), nil, args.Opts{"-X", "PUT"}},
		{filepath.Join("bin", "delete.exe"), nil, args.Opts{"-X", "DELETE"}},
		{filepath.Join("bin", "head"), nil, args.Opts{"-I"}},
		{"head", args.Opts{"--request", "GET"}, args.Opts{"--request", "GET"}},
		{"post", args.Opts{"-I"}, args.Opts{"-I"}},
		{"delete", args.Opts{"-X", "PUT"}, args.Opts{"-X", "PUT"}},
		{"curlie", nil, nil},
	} {
		if got := defaultMethodForName(tc.name, tc.opts); !slices.Equal(got, tc.want) {
			t.Errorf("defaultMethodForName(%q, %q) = %q; want %q", tc.name, tc.opts, got, tc.want)
		}
	}
}
