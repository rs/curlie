package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/rs/curlie/args"
	"github.com/rs/curlie/formatter"
	"golang.org/x/term"
)

var (
	version = "v0.0.0-LOCAL"
	date    = "0000-00-00T00:00:00Z"
)

func main() {
	// handle `curlie version` separately from `curl --version`
	if len(os.Args) == 2 && os.Args[1] == "version" {
		fmt.Printf("curlie %s (%s)\n", version, date)
		os.Exit(0)
		return
	}

	// *nixes use 0, 1, 2
	// Windows uses random numbers
	stdinFd := int(os.Stdin.Fd())
	stdoutFd := int(os.Stdout.Fd())
	stderrFd := int(os.Stderr.Fd())

	// A nonempty NO_COLOR disables generated colors without disabling formatting.
	scheme := formatter.DefaultColorScheme
	if os.Getenv("NO_COLOR") != "" || setupWindowsConsole(stdoutFd) != nil {
		scheme = formatter.ColorScheme{}
	}
	os.Exit(run(os.Args, os.Stdin, os.Stdout, os.Stderr, term.IsTerminal(stdinFd), term.IsTerminal(stdoutFd), term.IsTerminal(stderrFd), scheme))
}

func run(argv []string, stdin io.Reader, rawStdout, rawStderr io.Writer, stdinIsTerm, stdoutIsTerm, stderrIsTerm bool, scheme formatter.ColorScheme) int {
	input := &bytes.Buffer{}
	var inputWriter io.Writer = input
	opts := args.Parse(argv)

	verbose := opts.Bool([]string{"v", "verbose"}, []string{"no-verbose"})
	quiet := opts.Bool([]string{"s", "silent"}, []string{"no-silent"})
	noBuffer := opts.Bool([]string{"N", "no-buffer"}, []string{"buffer"})
	parallel := opts.Bool([]string{"Z", "parallel"}, []string{"no-parallel"})
	followRedirects := opts.Bool([]string{"L", "location", "location-trusted"}, []string{"no-location", "no-location-trusted"})
	pretty := opts.Remove("pretty")
	opts.Remove("i")

	if len(opts) == 0 {
		// Show help if no args
		opts = append(opts, "-h", "all")
	} else {
		// Remove progress bar.
		opts = append(opts, "-s", "-S")
	}

	opts = defaultMethodForName(argv[0], opts)

	isHelp := opts.Has("h") || opts.Has("help")
	expectHeaders := !isHelp && !opts.Bool([]string{"V", "version"}, nil) && !opts.Bool([]string{"stderr"}, nil) && (verbose || ((pretty || stderrIsTerm) && !quiet))
	bufferStdout := expectHeaders && !noBuffer && !parallel
	outputSync := formatter.NewOutputSync(rawStdout, rawStderr, bufferStdout)
	stdout := outputSync.Stdout()
	stderr := outputSync.Stderr()

	if isHelp {
		stdout = &formatter.HelpAdapter{Out: stdout, CmdName: argv[0]}
	} else {
		isForm := opts.Has("F")
		if pretty || stdoutIsTerm {
			inputWriter = &formatter.JSON{
				Out:    inputWriter,
				Scheme: scheme,
			}
			// Format/colorize JSON output if stdout is to the terminal.
			stdout = &formatter.JSON{
				Out:    stdout,
				Scheme: scheme,
			}

			// Filter out binary output.
			stdout = &formatter.BinaryFilter{Out: stdout}
		}
		if pretty || stderrIsTerm {
			// If stderr is not redirected, output headers.
			if !quiet {
				opts = append(opts, "-v")
			}

			stderr = &formatter.HeaderColorizer{
				Out:    stderr,
				Scheme: scheme,
			}
		}
		hasInput := true
		if data := opts.Val("d"); data != "" {
			// If data is provided via -d, read it from there for the verbose mode.
			// XXX handle the @filename case.
			inputWriter.Write([]byte(data))
		} else if !stdinIsTerm {
			// If something is piped in to the command, tell curl to use it as input.
			opts = append(opts, "-d@-")
			// Tee the stdin to the buffer used show the posted data in verbose mode.
			stdin = io.TeeReader(stdin, inputWriter)
		} else {
			hasInput = false
		}
		if hasInput {
			if !headerSupplied(opts, "Content-Type") && !isForm {
				opts = append(opts, "-H", "Content-Type: application/json")
			}
		}
	}
	if !headerSupplied(opts, "Accept") {
		opts = append(opts, "-H", "Accept: application/json, */*")
	}
	if opts.Has("curl") {
		opts.Remove("curl")
		fmt.Fprint(rawStdout, "curl")
		for _, opt := range opts {
			if strings.IndexByte(opt, ' ') != -1 {
				fmt.Fprintf(rawStdout, " %q", opt)
			} else {
				fmt.Fprintf(rawStdout, " %s", opt)
			}
		}
		fmt.Fprintln(rawStdout)
		return 0
	}
	cmd := exec.Command("curl", opts...)
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cleaner := &formatter.HeaderCleaner{
		Out:             stderr,
		Verbose:         verbose,
		Post:            input,
		FollowRedirects: followRedirects,
	}
	if bufferStdout {
		cleaner.OnTransferStart = outputSync.Rearm
		cleaner.OnHeadersStart = outputSync.MarkHeadersStarted
		cleaner.OnHeadersDone = outputSync.Release
	}
	cmd.Stderr = cleaner
	if (opts.Has("I") || opts.Has("head")) && stdoutIsTerm {
		cmd.Stdout = io.Discard
	}
	status := 0
	runErr := cmd.Run()
	if err := outputSync.Flush(); err != nil && runErr == nil {
		fmt.Fprintln(stderr, err)
		status = 1
	}
	if runErr != nil {
		switch err := runErr.(type) {
		case *exec.ExitError:
			if err.Stderr != nil {
				fmt.Fprint(stderr, string(err.Stderr))
			}
			if ws, ok := err.ProcessState.Sys().(syscall.WaitStatus); ok {
				status = ws.ExitStatus()
			}
		default:
			fmt.Fprintln(stderr, err)
			status = 1
		}
	}
	return status
}

func headerSupplied(opts args.Opts, header string) bool {
	header = strings.ToLower(header)
	for _, h := range append(opts.Vals("H"), opts.Vals("header")...) {
		h = strings.ToLower(h)
		// curl sends "Name;" as an empty header and suppresses it with trailing whitespace.
		if strings.HasPrefix(h, header+":") || strings.TrimRight(h, " \t") == header+";" {
			return true
		}
	}
	return false
}

func defaultMethodForName(name string, opts args.Opts) args.Opts {
	if opts.Has("X") || opts.Has("request") || opts.Has("I") || opts.Has("head") {
		return opts
	}
	switch name := strings.TrimSuffix(filepath.Base(name), ".exe"); name {
	case "post", "put", "delete":
		return append(opts, "-X", strings.ToUpper(name))
	case "head":
		return append(opts, "-I")
	}
	return opts
}
