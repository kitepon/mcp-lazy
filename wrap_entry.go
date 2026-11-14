package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Both entry conversion and legacy config transactions use these field values.
func wrapEntryChanges(command string, args []string, relay string, managed envFlags) map[string]any {
	changes := map[string]any{
		"command": relay,
		"args":    stringsToAny(append([]string{command}, args...)),
	}
	for name, value := range managed {
		changes["env."+name] = value
	}
	return changes
}

func wrapEntryCommand(args []string) int {
	fs := flag.NewFlagSet("wrap-entry", flag.ContinueOnError)
	// Flag errors may contain the supplied env value; keep diagnostics value-free.
	fs.SetOutput(io.Discard)
	jsonMode := fs.Bool("json", false, "read one entry from stdin and write JSON to stdout")
	relay := fs.String("relay", "", "relay executable (default: this executable)")
	managed := envFlags{}
	fs.Var(managed, "env", "MCP_LAZY_NAME=value; repeat to set relay options")
	if err := fs.Parse(args); err != nil || !*jsonMode || fs.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: mcp-lazy wrap-entry --json [--relay PATH] [--env MCP_LAZY_NAME=value]")
		return 2
	}
	var err error
	if *relay == "" {
		*relay, err = os.Executable()
		if err != nil {
			fmt.Fprintln(os.Stderr, "mcp-lazy: cannot locate relay executable")
			return 1
		}
	}
	*relay, err = filepath.Abs(*relay)
	if err != nil {
		fmt.Fprintln(os.Stderr, "mcp-lazy: invalid relay path")
		return 2
	}
	if info, err := os.Stat(*relay); err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		fmt.Fprintln(os.Stderr, "mcp-lazy: relay binary must be an existing executable file")
		return 2
	}
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, "mcp-lazy: reading entry failed")
		return 1
	}
	entry, err := decodeConfig(data, "claude")
	if err != nil {
		fmt.Fprintln(os.Stderr, "mcp-lazy: expected one JSON entry object")
		return 1
	}
	if err := validateStdioEntry(entry); err != nil {
		fmt.Fprintln(os.Stderr, "mcp-lazy:", err)
		return 1
	}
	argv, _, err := entryArgs(entry)
	if err != nil {
		fmt.Fprintln(os.Stderr, "mcp-lazy:", err)
		return 1
	}
	env, err := entryEnv(entry)
	if err != nil {
		fmt.Fprintln(os.Stderr, "mcp-lazy:", err)
		return 1
	}
	members, _, err := jsonMembers(data)
	if err == nil {
		for _, member := range members {
			if member.key == "env" && entry["env"] != nil {
				_, _, err = jsonMembers(data[member.valueStart:member.end])
			}
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "mcp-lazy: ambiguous JSON entry fields")
		return 1
	}
	command := entry["command"].(string)
	if relayCommand(command, *relay) {
		fmt.Fprintln(os.Stderr, "mcp-lazy: entry already points at a relay; supply the direct entry")
		return 1
	}
	for field, value := range wrapEntryChanges(command, argv, *relay, managed) {
		if strings.HasPrefix(field, "env.") {
			env[strings.TrimPrefix(field, "env.")] = value
			entry["env"] = env
		} else {
			entry[field] = value
		}
	}
	if err := json.NewEncoder(os.Stdout).Encode(entry); err != nil {
		fmt.Fprintln(os.Stderr, "mcp-lazy: writing entry failed")
		return 1
	}
	return 0
}
