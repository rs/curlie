# Curlie

If you like the interface of [HTTPie](https://httpie.org) but miss the features of [curl](https://curl.haxx.se), curlie is what you are searching for. Curlie is a frontend to `curl` that adds the ease of use of `httpie`, without compromising on features and performance. All `curl` options are exposed with syntax sugar and output formatting inspired from `httpie`.

## Install

Using [homebrew](https://brew.sh/):

```sh
brew install curlie
```

Using [webi](https://webinstall.dev/curlie/):

```sh
# macOS / Linux
curl -sS https://webinstall.dev/curlie | bash
```

```pwsh
# Windows
curl.exe -A "MS" https://webinstall.dev/curlie | powershell
```

Using [eget](https://github.com/zyedidia/eget):

```sh
# Ubuntu/Debian
eget rs/curlie -a deb --to=curlie.deb
sudo dpkg -i curlie.deb
```

Using [macports](https://www.macports.org):

```sh
sudo port install curlie
```

Using [pkg](https://man.freebsd.org/pkg/8):

```sh
pkg install curlie
```

Using [go](https://golang.org/):

```sh
go install github.com/rs/curlie@latest
```

Using [scoop](https://scoop.sh/):

```sh
scoop install curlie
```

Using [mise](https://github.com/jdx/mise):

```sh
mise use -g curlie@latest
```

Or download a [binary package](https://github.com/rs/curlie/releases/latest).

## Usage

Synopsis:

```sh
curlie [CURL_OPTIONS...] [METHOD] URL [ITEM [ITEM]]
```

Curlie's URL and request shortcuts assume HTTP or HTTPS. For other protocols such as IMAPS (`imaps://`) and POP3 (`pop3://`), use `curl` directly.

Simple GET:

![Simple GET request example](doc/get.png)

Custom method, headers and JSON data:

![Custom PUT request with headers and JSON data example](doc/put.png)

### Request headers

Curlie adds `Accept: application/json, */*` unless you supply an `Accept` header on the command line. If the server uses content negotiation, request a specific format with `curlie https://example.com/ 'Accept:text/html'` or use `-H 'Accept: */*'` for curl's usual default.

Curlie can add `Content-Type: application/json` even when you pass form-encoded data with `-d`. Set the content type explicitly for forms:

```sh
curlie -H 'Content-Type: application/x-www-form-urlencoded' \
  -d 'foo=bar' https://example.com/form
```

### Nested JSON fields

In JSON request mode (the default when `-F`/`--form` is not used), field names support HTTPie nested JSON bracket paths (`https://httpie.io/docs/cli/nested-json`):

```sh
curlie POST https://example.com \
  'search[type]=id' 'search[id]:=1' 'search[keywords][]=APIs' 'items[1]=second'
```

- **Escaping:** Backslash-escaped brackets (`\[` and `\]`) and backslashes (`\\`) stay literal in the resulting key (for example, `a\[b\]=val` produces `{"a[b]":"val"}`, and `object[\1]=str` stores string key `"1"` instead of an array index). Flat keys without brackets are left unchanged.
- **Bounds & errors:** Nested paths are capped at depth 32, arrays at length 1024, and serialized JSON payloads at 1 MiB. Malformed bracket sequences (unclosed/unmatched/nested brackets or trailing text), invalid or oversized array indices, and incompatible container types (such as mixing a root array with a flat field) return a clear error and exit non-zero instead of silently altering the payload.
- **Migration note:** Keys containing unescaped brackets that previously failed to parse or clashed with an existing container were stored as literal flat keys. Escape those brackets with `\[` and `\]` if you want them treated as literal characters.

### Piping and streaming responses

Curlie pretty-prints JSON in the terminal, preserving apostrophes in keys and string values. Omit `--pretty` when piping raw JSON to another command. To page a response in color, use `--pretty` to force formatting and `less -R` to display the colors:

```sh
curlie --pretty https://api.github.com/repos/rs/curlie | less -R
```

The pipe sends the response body to `less`; headers still go to stderr. This scrolls one response; it does not fetch additional API pages.

By default, curl writes `--write-out` text to `stdout` after the response body. Start the format with `%{stderr}` to send timing information to `stderr` and pipe only the body:

```sh
curlie --write-out '%{stderr}time_total: %{time_total}s\n' GET https://example.com
```

Curlie formats data as it arrives, but curl can buffer it first. For server-sent events and other streams, disable curl's output buffering with `--no-buffer` (`-N`):

```sh
curlie --no-buffer https://example.com/events
```

### Default curl options

Curlie runs `curl`, so your `.curlrc` settings apply to both commands. To return a nonzero exit status on HTTP errors and discard the response body, add this line to `.curlrc`:

```text
fail
```

To keep the body, use `fail-with-body` instead of `fail`, or pass `--fail-with-body` on the command line without setting `fail`.

To apply a setting only to selected requests, put it in a separate file and load it alongside curl's defaults:

```sh
curlie --config ./curlie.conf https://example.com/
```

## Build

Build with [goreleaser](https://goreleaser.com) to test that all platforms compile properly.

```sh
goreleaser build --clean --snapshot
```

Or for your current platform only.

```sh
goreleaser build --clean --snapshot --single-target
```

## Differences with httpie

* Like `curl` but unlike `httpie`, headers are written on `stderr` instead of `stdout`.
* Output formatting is done on the fly. Use `--no-buffer` to turn off curl's output buffering.
* Use the `--curl` option to print executed curl command.

## License

All source code is licensed under the [MIT License](https://raw.github.com/rs/curlie/master/LICENSE).
