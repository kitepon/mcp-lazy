package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func runCLI(t *testing.T, stdin string, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(relayBinary, args...)
	cmd.Stdin = strings.NewReader(stdin)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	code := 0
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			t.Fatal(err)
		}
		code = exit.ExitCode()
	}
	return out.String(), errOut.String(), code
}

func TestHelpExitsZeroAndListsEverySubcommand(t *testing.T) {
	for _, args := range [][]string{{"-help"}, {"--help"}, {"-h"}, {"help"}} {
		out, errOut, code := runCLI(t, "", args...)
		if code != 0 || errOut != "" || !strings.Contains(out, "wrap-entry") || !strings.Contains(out, "config wrap|reapply|unwrap|status") {
			t.Fatalf("%v: code %d out %q err %q", args, code, out, errOut)
		}
	}
	for _, args := range [][]string{{"wrap-entry", "-help"}, {"config", "--help"}, {"config", "help"}, {"config", "wrap", "-h"}, {"help", "config"}, {"help", "wrap-entry"}} {
		out, errOut, code := runCLI(t, "", args...)
		if code != 0 || errOut != "" || !strings.Contains(out, "usage: mcp-lazy") {
			t.Fatalf("%v: code %d out %q err %q", args, code, out, errOut)
		}
	}
	if out, _, _ := runCLI(t, "", "config", "--help"); !strings.Contains(out, "unwrap") || !strings.Contains(out, "status") {
		t.Fatalf("config help omits actions: %q", out)
	}
}

func TestConfigAndWrapEntryErrorsNameTheRealReason(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "c.json")
	os.WriteFile(file, []byte("{}"), 0o600)
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"config", "bogus"}, "unknown config action \"bogus\" (use wrap, reapply, unwrap or status)"},
		{[]string{"config"}, "missing config action"},
		{[]string{"config", "wrap", "--client", "vscode", "--file", file, "--server", "s"}, "unsupported --client \"vscode\""},
		{[]string{"config", "wrap", "--client", "claude", "--server", "s"}, "missing required flag(s): --file"},
		{[]string{"config", "wrap", "--client", "claude", "--file", file, "--server", "s", "extra"}, "unexpected extra argument"},
		{[]string{"wrap-entry"}, "--json is required"},
		{[]string{"wrap-entry", "--json", "extra"}, "unexpected extra argument"},
		{[]string{"wrap-entry", "--json", "--bogus"}, "flag provided but not defined: -bogus"},
		{[]string{"--check"}, "missing server command"},
		{[]string{"help", "nothing"}, "unknown help topic"},
	}
	for _, c := range cases {
		_, errOut, code := runCLI(t, "", c.args...)
		if code != 2 || !strings.Contains(errOut, c.want) {
			t.Fatalf("%v: code %d stderr %q, want %q", c.args, code, errOut, c.want)
		}
	}
	for _, args := range [][]string{{"wrap-entry", "--json", "--env", "SECRET_TOKEN=hunter2"}, {"config", "wrap", "--env=SECRET_TOKEN=hunter2"}} {
		_, errOut, code := runCLI(t, "", args...)
		if code != 2 || strings.Contains(errOut, "hunter2") || !strings.Contains(errOut, "MCP_LAZY_NAME=value") {
			t.Fatalf("%v: code %d stderr %q", args, code, errOut)
		}
	}
}

func TestExecutableFile(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "plain")
	os.WriteFile(plain, nil, 0o644)
	exe := filepath.Join(dir, "exe")
	os.WriteFile(exe, nil, 0o755)
	if !executableFile(exe) || executableFile(dir) || executableFile(filepath.Join(dir, "missing")) {
		t.Fatal("executable file, directory or missing path misjudged")
	}
	if runtime.GOOS != "windows" && executableFile(plain) {
		t.Fatal("non-executable file accepted on a POSIX platform")
	}
}

// Go reports 0o666/0o444 for Windows files, so execute bits must not be required there.
func TestExecutableModeByPlatform(t *testing.T) {
	for _, c := range []struct {
		goos string
		mode os.FileMode
		want bool
	}{
		{"linux", 0o755, true}, {"darwin", 0o700, true}, {"linux", 0o644, false},
		{"windows", 0o666, true}, {"windows", 0o444, true},
		{"windows", os.ModeDir | 0o777, false}, {"linux", os.ModeDir | 0o755, false},
	} {
		if got := executableMode(c.goos, c.mode); got != c.want {
			t.Fatalf("%s %v: got %v", c.goos, c.mode, got)
		}
	}
}
