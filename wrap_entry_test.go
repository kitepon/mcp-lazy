package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func wrapEntryRun(t *testing.T, root, input string, args ...string) ([]byte, []byte, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, relayBinary, append([]string{"wrap-entry"}, args...)...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "HOME="+filepath.Join(root, "home"),
		"XDG_CONFIG_HOME="+filepath.Join(root, "config-home"),
		"XDG_CACHE_HOME="+filepath.Join(root, "cache-home"),
		"XDG_STATE_HOME="+filepath.Join(root, "state-home"),
		"MCP_LAZY_IDLE_STOP=invalid-runtime-env")
	cmd.Stdin = strings.NewReader(input)
	var out, diagnostic bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &diagnostic
	err := cmd.Run()
	return out.Bytes(), diagnostic.Bytes(), err
}

func wrapEntryTree(t *testing.T, root string) map[string]string {
	t.Helper()
	snapshot := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		snapshot[path] = info.Mode().String()
		if !entry.IsDir() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			snapshot[path] += string(data)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func TestWrapEntryMatchesConfigWithoutWrites(t *testing.T) {
	const entry = `{"command":"node","args":["server.mjs","--original"],"env":{"KEEP":"private-fixture","MCP_LAZY_IDLE_STOP":"30s"},"cwd":"/project","env_vars":["CODEX_HOME"],"enabled":true,"large":9007199254740993}`
	for _, client := range []string{"claude", "cursor", "codex", "grok"} {
		t.Run(client, func(t *testing.T) {
			root := t.TempDir()
			path, state := filepath.Join(root, "client-config"), filepath.Join(root, "legacy-state")
			initial := `{"mcpServers":{"sample":` + entry + `}}`
			if client == "codex" || client == "grok" {
				initial = "[mcp_servers.sample]\ncommand='node'\nargs=['server.mjs','--original']\ncwd='/project'\nenv_vars=['CODEX_HOME']\nenabled=true\nlarge=9007199254740993\n[mcp_servers.sample.env]\nKEEP='private-fixture'\nMCP_LAZY_IDLE_STOP='30s'\n"
			}
			if err := os.WriteFile(path, []byte(initial), 0o600); err != nil {
				t.Fatal(err)
			}
			extra := []string{"--relay", relayBinary, "--env", "MCP_LAZY_IDLE_STOP=1s", "--env", "MCP_LAZY_IDLE_STOP=0", "--env", "MCP_LAZY_CACHE_DIR=" + filepath.Join(root, "home", ".cache", "mcp-lazy", "approval-box-"+client)}
			configMust(t, "wrap", client, path, state, extra...)
			expected, err := serverEntry(configRead(t, path, client), client, "sample")
			if err != nil {
				t.Fatal(err)
			}
			before := wrapEntryTree(t, root)
			out, diagnostic, err := wrapEntryRun(t, root, entry, append([]string{"--json"}, extra...)...)
			if err != nil || len(diagnostic) != 0 {
				t.Fatalf("wrap-entry: %v %s", err, diagnostic)
			}
			actual, err := decodeConfig(out, "claude")
			wantJSON, _ := json.Marshal(expected)
			gotJSON, _ := json.Marshal(actual)
			if err != nil || !bytes.Equal(wantJSON, gotJSON) || !bytes.HasSuffix(out, []byte("\n")) {
				t.Fatal("entry differs from config wrap or is not one JSON object plus newline")
			}
			if !reflect.DeepEqual(before, wrapEntryTree(t, root)) {
				t.Fatal("wrap-entry created or changed files in cwd/HOME/XDG/state")
			}
		})
	}
}

func TestWrapEntryAbsentArgsAndEnvShapes(t *testing.T) {
	for _, suffix := range []string{"", `,"env":null`, `,"env":{}`} {
		t.Run(suffix, func(t *testing.T) {
			root := t.TempDir()
			input := `{"command":"node","large":9007199254740993` + suffix + `}`
			before := wrapEntryTree(t, root)
			out, diagnostic, err := wrapEntryRun(t, root, input, "--json")
			if err != nil {
				t.Fatalf("wrap-entry: %v %s", err, diagnostic)
			}
			actual, err := decodeConfig(out, "claude")
			expected, _ := decodeConfig([]byte(input), "claude")
			expected["command"], expected["args"] = relayBinary, []any{"node"}
			if err != nil || !reflect.DeepEqual(expected, actual) {
				t.Fatal("default relay, absent args, env shape or exact number changed")
			}
			if !reflect.DeepEqual(before, wrapEntryTree(t, root)) {
				t.Fatal("wrap-entry created files")
			}
		})
	}
}

func TestWrapEntryRejectsInvalidInputWithoutOutputOrWrites(t *testing.T) {
	cases := []struct {
		name, input string
		args        []string
	}{
		{"relayed", `{"command":"/tmp/mcp-lazy-old","args":["node"]}`, nil},
		{"invalid-env-flag", `{"command":"node"}`, []string{"--json", "--env", "TOKEN=private-fixture"}},
		{"missing-json-flag", `{"command":"node"}`, []string{}},
		{"trailing-argument", `{"command":"node"}`, []string{"--json", "extra"}},
		{"malformed", `{"command":`, nil},
		{"trailing-json", `{"command":"node"} {}`, nil},
		{"null", `null`, nil},
		{"array", `[]`, nil},
		{"url", `{"command":"node","url":"https://example.invalid"}`, nil},
		{"command", `{"command":""}`, nil},
		{"args", `{"command":"node","args":[1]}`, nil},
		{"env", `{"command":"node","env":{"TOKEN":1}}`, nil},
		{"duplicate-command", `{"command":"node","command":"other"}`, nil},
		{"duplicate-env", `{"command":"node","env":{"KEEP":"a","KEEP":"b"}}`, nil},
		{"missing-relay", `{"command":"node"}`, []string{"--json", "--relay", "/no-such-directory/mcp-lazy"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if tc.args == nil {
				tc.args = []string{"--json"}
			}
			before := wrapEntryTree(t, root)
			out, diagnostic, err := wrapEntryRun(t, root, tc.input, tc.args...)
			if err == nil || len(out) != 0 || len(diagnostic) == 0 {
				t.Fatalf("expected failure with empty stdout and stderr, got %v", err)
			}
			if bytes.Contains(diagnostic, []byte("private-fixture")) {
				t.Fatal("error diagnostic exposed the env value")
			}
			if !reflect.DeepEqual(before, wrapEntryTree(t, root)) {
				t.Fatal("failed wrap-entry changed files")
			}
		})
	}
}
