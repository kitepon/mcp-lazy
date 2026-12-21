package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUnwritableCacheDirIsReportedOnceAndRelayContinues(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	dir := t.TempDir()
	locked := filepath.Join(dir, "locked")
	if err := os.Mkdir(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o700) })
	c := startArgs(t, dir, nil, []string{"--cache-dir", filepath.Join(locked, "cache"), "--", os.Args[0], "-test.run=^$"})
	c.handshake("unwritable")
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(c.stderr.String(), "cache not saved") && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if got := strings.Count(c.stderr.String(), "cache not saved"); got != 1 {
		t.Fatalf("want exactly one cache warning, got %d: %q", got, c.stderr.String())
	}
}

func TestInvalidLogFileExitsTwoBeforeStartingTheServer(t *testing.T) {
	dir := t.TempDir()
	_, errOut, code := runCLI(t, "", "--log-file", filepath.Join(dir, "missing", "x.log"), "--", os.Args[0], "-test.run=^$")
	if code != 2 || !strings.Contains(errOut, "cannot open log file") {
		t.Fatalf("code %d stderr %q", code, errOut)
	}
}

func runWithoutHome(t *testing.T, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(relayBinary, args...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")} // no HOME and no XDG_CACHE_HOME: os.UserCacheDir fails
	cmd.Stdin = strings.NewReader("")
	out, err := cmd.CombinedOutput()
	code := 0
	if exit, ok := err.(*exec.ExitError); ok {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return string(out), code
}

func TestNoUserCacheDirectoryRunsUncachedWithoutSharedTempFallback(t *testing.T) {
	out, code := runWithoutHome(t, "--", os.Args[0], "-test.run=^$")
	if code != 0 || !strings.Contains(out, "running without a cache") {
		t.Fatalf("relay: code %d out %q", code, out)
	}
	out, code = runWithoutHome(t, "--check", "--", os.Args[0], "-test.run=^$")
	if code != 2 || !strings.Contains(out, "MCP_LAZY_CACHE_DIR") {
		t.Fatalf("check: code %d out %q", code, out)
	}
}

func TestSaveCacheWithoutPathIsANoOp(t *testing.T) {
	r := &relay{cache: &cacheFile{}}
	if err := r.saveCache(); err != nil {
		t.Fatal(err)
	}
}
