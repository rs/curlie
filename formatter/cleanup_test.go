package formatter

import (
	"bytes"
	"strings"
	"testing"
)

func TestHeaderCleanerOnHeadersDone(t *testing.T) {
	tests := []struct {
		name            string
		verbose         bool
		followRedirects bool
		post            string
		chunks          []string
		wantCallbacks   int
		wantOut         string
	}{
		{
			name: "http1_200_split_chunks",
			chunks: []string{
				"* Trying 127.0.0.1...\n> GET / HTTP/1.1\r\n> \r\n< HTTP/1.1 200 OK\r\n< Content-Ty",
				"pe: application/json\r\n< \r\n{ [10 bytes data]\n* Closing connection\n",
			},
			wantCallbacks: 1,
			wantOut:       "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n\r\n",
		},
		{
			name: "http2_200_no_reason",
			chunks: []string{
				"> GET / HTTP/2\r\n> \r\n< HTTP/2 200 \r\n< content-type: application/json\r\n< \r\n",
			},
			wantCallbacks: 1,
			wantOut:       "HTTP/2 200 \r\ncontent-type: application/json\r\n\r\n",
		},
		{
			name: "100_continue_without_blank_line",
			chunks: []string{
				"< HTTP/1.1 100 Continue\r\n} [7 bytes data]\n* We are completely uploaded\n< HTTP/1.1 200 OK\r\n< Content-Length: 2\r\n< \r\n",
			},
			wantCallbacks: 1,
			wantOut:       "HTTP/1.1 100 Continue\r\nHTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\n",
		},
		{
			name: "103_early_hints_with_blank_line",
			chunks: []string{
				"< HTTP/1.1 103 Early Hints\r\n< Link: </style.css>; rel=preload\r\n< \r\n< HTTP/1.1 200 OK\r\n< Content-Length: 2\r\n< \r\n",
			},
			wantCallbacks: 1,
			wantOut:       "HTTP/1.1 103 Early Hints\r\nLink: </style.css>; rel=preload\r\n\r\nHTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\n",
		},
		{
			name: "proxy_connect_200_connection_established",
			chunks: []string{
				"> CONNECT example.com:443 HTTP/1.1\r\n> \r\n< HTTP/1.1 200 Connection established\r\n< \r\n* CONNECT phase completed\n> GET / HTTP/2\r\n> \r\n< HTTP/2 200\r\n< content-type: application/json\r\n< \r\n",
			},
			wantCallbacks: 1,
			wantOut:       "HTTP/1.1 200 Connection established\r\n\r\nHTTP/2 200\r\ncontent-type: application/json\r\n\r\n",
		},
		{
			name:            "redirect_followed_waits_for_final_response",
			followRedirects: true,
			chunks: []string{
				"< HTTP/1.1 302 Found\r\n< Location: /final\r\n< \r\n",
				"* Issue another request\n< HTTP/1.1 200 OK\r\n< Content-Type: application/json\r\n< \r\n",
			},
			wantCallbacks: 1,
			wantOut:       "HTTP/1.1 302 Found\r\nLocation: /final\r\n\r\nHTTP/1.1 200 OK\r\nContent-Type: application/json\r\n\r\n",
		},
		{
			name:            "redirect_without_location_releases_immediately",
			followRedirects: true,
			chunks: []string{
				"< HTTP/1.1 302 Found\r\n< Content-Length: 5\r\n< \r\n",
			},
			wantCallbacks: 1,
			wantOut:       "HTTP/1.1 302 Found\r\nContent-Length: 5\r\n\r\n",
		},
		{
			name:            "redirect_not_followed_releases_immediately",
			followRedirects: false,
			chunks: []string{
				"< HTTP/1.1 302 Found\r\n< Location: /final\r\n< \r\n",
			},
			wantCallbacks: 1,
			wantOut:       "HTTP/1.1 302 Found\r\nLocation: /final\r\n\r\n",
		},
		{
			name: "trailers_do_not_trigger_second_callback",
			chunks: []string{
				"< HTTP/2 200\r\n< trailer: x-checksum\r\n< \r\n",
				"< x-checksum: abc\r\n< \r\n",
			},
			wantCallbacks: 1,
			wantOut:       "HTTP/2 200\r\ntrailer: x-checksum\r\n\r\nx-checksum: abc\r\n\r\n",
		},
		{
			name:    "verbose_with_post_body",
			verbose: true,
			post:    `{"a":1}`,
			chunks: []string{
				"> POST / HTTP/1.1\r\n> \r\n} [7 bytes data]\n< HTTP/1.1 200 OK\r\n< \r\n",
			},
			wantCallbacks: 1,
			wantOut:       "POST / HTTP/1.1\r\n\r\n{\"a\":1}\n\nHTTP/1.1 200 OK\r\n\r\n",
		},
		{
			name: "error_without_headers_never_triggers_callback",
			chunks: []string{
				"*   Trying 127.0.0.1:1...\n* Closing connection\ncurl: (7) Failed to connect\n",
			},
			wantCallbacks: 0,
			wantOut:       "curl: (7) Failed to connect\n",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			callbacks := 0
			outAtCallback := ""
			var postBuf *bytes.Buffer
			if tc.post != "" {
				postBuf = bytes.NewBufferString(tc.post)
			}
			hc := &HeaderCleaner{
				Out:             &out,
				Verbose:         tc.verbose,
				Post:            postBuf,
				FollowRedirects: tc.followRedirects,
				OnHeadersDone: func() {
					callbacks++
					outAtCallback = out.String()
				},
			}
			for _, chunk := range tc.chunks {
				if _, err := hc.Write([]byte(chunk)); err != nil {
					t.Fatalf("Write(%q) failed: %v", chunk, err)
				}
			}
			if callbacks != tc.wantCallbacks {
				t.Fatalf("OnHeadersDone called %d times, want %d", callbacks, tc.wantCallbacks)
			}
			if out.String() != tc.wantOut {
				t.Fatalf("out = %q, want %q", out.String(), tc.wantOut)
			}
			if tc.wantCallbacks > 0 && !strings.HasSuffix(outAtCallback, "\n") {
				t.Fatalf("headers not flushed to Out before OnHeadersDone; outAtCallback = %q", outAtCallback)
			}
		})
	}
}

func TestHeaderCleanerRedirectCallbackOnlyAfterFinalHeaders(t *testing.T) {
	var out bytes.Buffer
	callbacks := 0
	hc := &HeaderCleaner{
		Out:             &out,
		FollowRedirects: true,
		OnHeadersDone: func() {
			callbacks++
		},
	}

	// First response is 302 with Location: callback must NOT fire yet.
	if _, err := hc.Write([]byte("< HTTP/1.1 302 Found\r\n< Location: /next\r\n< \r\n")); err != nil {
		t.Fatal(err)
	}
	if callbacks != 0 {
		t.Fatalf("expected 0 callbacks after 302 redirect, got %d", callbacks)
	}

	// Final 200 response: callback must fire once its headers complete.
	if _, err := hc.Write([]byte("< HTTP/1.1 200 OK\r\n< Content-Type: application/json\r\n< \r\n")); err != nil {
		t.Fatal(err)
	}
	if callbacks != 1 {
		t.Fatalf("expected 1 callback after 200 response, got %d", callbacks)
	}
}

func TestHeaderCleanerMultiTransfer(t *testing.T) {
	t.Run("two_transfers_with_request_lines_in_single_write", func(t *testing.T) {
		var out bytes.Buffer
		var events []string
		hc := &HeaderCleaner{
			Out:     &out,
			Verbose: true,
			OnTransferStart: func() {
				events = append(events, "transfer_start:"+out.String())
			},
			OnHeadersStart: func() {
				events = append(events, "headers_start")
			},
			OnHeadersDone: func() {
				events = append(events, "headers_done:"+out.String())
			},
		}

		payload := "> GET /one HTTP/1.1\r\n> \r\n< HTTP/1.1 200 OK\r\n< \r\n* Connection #0 left intact\n" +
			"> GET /two HTTP/1.1\r\n> \r\n< HTTP/1.1 201 Created\r\n< \r\n"
		if _, err := hc.Write([]byte(payload)); err != nil {
			t.Fatal(err)
		}

		wantEvents := []string{
			"headers_start",
			"headers_done:GET /one HTTP/1.1\r\n\r\nHTTP/1.1 200 OK\r\n\r\n",
			"transfer_start:GET /one HTTP/1.1\r\n\r\nHTTP/1.1 200 OK\r\n\r\n* Connection #0 left intact\n",
			"headers_start",
			"headers_done:GET /one HTTP/1.1\r\n\r\nHTTP/1.1 200 OK\r\n\r\n* Connection #0 left intact\nGET /two HTTP/1.1\r\n\r\nHTTP/1.1 201 Created\r\n\r\n",
		}
		if len(events) != len(wantEvents) {
			t.Fatalf("events = %#v, want %#v", events, wantEvents)
		}
		for i := range wantEvents {
			if events[i] != wantEvents[i] {
				t.Fatalf("events[%d] = %q, want %q", i, events[i], wantEvents[i])
			}
		}
	})

	t.Run("two_transfers_without_request_lines", func(t *testing.T) {
		var out bytes.Buffer
		starts, dones := 0, 0
		hc := &HeaderCleaner{
			Out: &out,
			OnTransferStart: func() {
				starts++
			},
			OnHeadersDone: func() {
				dones++
			},
		}

		if _, err := hc.Write([]byte("< HTTP/1.1 200 OK\r\n< \r\n")); err != nil {
			t.Fatal(err)
		}
		if starts != 0 || dones != 1 {
			t.Fatalf("after transfer 1: starts=%d dones=%d", starts, dones)
		}

		if _, err := hc.Write([]byte("< HTTP/1.1 200 OK\r\n< \r\n")); err != nil {
			t.Fatal(err)
		}
		if starts != 1 || dones != 2 {
			t.Fatalf("after transfer 2: starts=%d dones=%d", starts, dones)
		}
	})

	t.Run("redirect_transfer_followed_by_next_transfer", func(t *testing.T) {
		var out bytes.Buffer
		starts, dones := 0, 0
		hc := &HeaderCleaner{
			Out:             &out,
			FollowRedirects: true,
			OnTransferStart: func() {
				starts++
			},
			OnHeadersDone: func() {
				dones++
			},
		}

		if _, err := hc.Write([]byte("> GET /r HTTP/1.1\r\n> \r\n< HTTP/1.1 302 Found\r\n< Location: /f\r\n< \r\n> GET /f HTTP/1.1\r\n> \r\n< HTTP/1.1 200 OK\r\n< \r\n")); err != nil {
			t.Fatal(err)
		}
		if starts != 0 || dones != 1 {
			t.Fatalf("after redirected transfer 1: starts=%d dones=%d", starts, dones)
		}

		if _, err := hc.Write([]byte("> GET /two HTTP/1.1\r\n> \r\n< HTTP/1.1 200 OK\r\n< \r\n")); err != nil {
			t.Fatal(err)
		}
		if starts != 1 || dones != 2 {
			t.Fatalf("after transfer 2: starts=%d dones=%d", starts, dones)
		}
	})
}
