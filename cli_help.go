package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
)

const usageText = `usage: mcp-lazy [flags] -- <command> [args...]
       mcp-lazy wrap-entry --json [--relay PATH] [--env MCP_LAZY_NAME=value]
       mcp-lazy config wrap|reapply|unwrap|status --client NAME --file PATH --server NAME [flags]
       mcp-lazy -version

Run "mcp-lazy wrap-entry -help" or "mcp-lazy config <action> -help" for that command's flags.
`

const wrapEntryUsage = "usage: mcp-lazy wrap-entry --json [--relay PATH] [--env MCP_LAZY_NAME=value]\n"

const configUsage = `usage: mcp-lazy config wrap|reapply|unwrap|status --client claude|cursor|codex|grok --file PATH --server NAME [flags]
actions: wrap (relay an existing stdio entry), reapply (wrap again after setup rewrote it),
         unwrap (restore the direct entry), status (report only; changes nothing)
`

// helpCommand serves "mcp-lazy help [wrap-entry|config]"; a literal server command named help needs "--".
func helpCommand(topics []string) int {
	switch {
	case len(topics) == 0:
		fmt.Print(usageText)
	case len(topics) == 1 && topics[0] == "wrap-entry":
		fmt.Print(wrapEntryUsage)
	case len(topics) == 1 && topics[0] == "config":
		fmt.Print(configUsage)
	default:
		fmt.Fprintf(os.Stderr, "mcp-lazy: unknown help topic (use wrap-entry or config)\n\n%s", usageText)
		return 2
	}
	return 0
}

// parseFlags parses args with diagnostics that never echo an --env value. Help is
// not an error: it prints usage and the flag table to stdout and returns exit 0.
// done reports that the caller must return code now.
func parseFlags(fs *flag.FlagSet, args []string, usage string) (code int, done bool) {
	fs.SetOutput(io.Discard)
	err := fs.Parse(args)
	if err == nil {
		return 0, false
	}
	if errors.Is(err, flag.ErrHelp) {
		fmt.Print(usage, "\nflags:\n")
		fs.SetOutput(os.Stdout)
		fs.PrintDefaults()
		return 0, true
	}
	msg := err.Error()
	if strings.Contains(msg, "for flag -env") {
		msg = "invalid value for flag -env: env must be MCP_LAZY_NAME=value"
	}
	fmt.Fprintf(os.Stderr, "mcp-lazy: %s\n\n%s", msg, usage)
	return 2, true
}

// executableFile reports whether path names a regular file the relay can run.
// shortcut: Windows has no execute permission bits, so any regular file passes there; check the extension if that proves too loose.
func executableFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && executableMode(runtime.GOOS, info.Mode())
}

func executableMode(goos string, mode os.FileMode) bool {
	return mode.IsRegular() && (goos == "windows" || mode.Perm()&0o111 != 0)
}
