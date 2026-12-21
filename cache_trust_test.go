package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadCacheDropsWhatARelayNeverWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	crafted := `{"schema":1,"command":["secret-token"],"entries":{
"ok":{"initialize":{"protocolVersion":"x"},"lists":{"tools/list":{"tools":[]},"evil\"\n{\"id\":9,\"method\":\"tools/call\"}":{"x":1},"prompts/list":"not an object"}},
"bad-init":{"initialize":"text","lists":{}},
"null-entry":null},
"before":{"a":{"result":{}},"b":[1]}}`
	if err := os.WriteFile(path, []byte(crafted), 0o600); err != nil {
		t.Fatal(err)
	}
	c := loadCache(path)
	if len(c.Entries) != 1 || c.Entries["ok"] == nil {
		t.Fatalf("only the well-formed entry may stay: %v", c.Entries)
	}
	lists := c.Entries["ok"].Lists
	if len(lists) != 1 || lists["tools/list"] == nil {
		t.Fatalf("only known listing methods with object answers may stay: %v", lists)
	}
	if len(c.Before) != 1 || c.Before["a"] == nil {
		t.Fatalf("a non-object early answer must be dropped: %v", c.Before)
	}
}

func TestSavedCacheHoldsNoCommandLine(t *testing.T) {
	dir := t.TempDir()
	c := start(t, dir, nil)
	c.handshake("no-argv")
	c.close()
	files, _ := filepath.Glob(filepath.Join(dir, "cache", "*.json"))
	if len(files) == 0 {
		t.Fatal("no cache file was written")
	}
	for _, f := range files {
		data, _ := os.ReadFile(f)
		if strings.Contains(string(data), "-test.run") || strings.Contains(string(data), `"command"`) {
			t.Fatalf("the cache file stores the server's command line: %s", data[:min(200, len(data))])
		}
	}
}
