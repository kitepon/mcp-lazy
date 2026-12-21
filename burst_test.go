package main

import (
	"fmt"
	"strings"
	"testing"
)

// burstCalls sends n tools/call requests without waiting and returns the answers in arrival order.
func burstCalls(t *testing.T, c *client, n, pad int, ordered bool) (ok int, failed []string) {
	t.Helper()
	filler := strings.Repeat("x", pad)
	go func() {
		for i := 0; i < n; i++ {
			c.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"echo","arguments":{"pad":"%s"}}}`, 100+i, filler))
		}
	}()
	for i := 0; i < n; i++ {
		m := c.read()
		if ordered && string(m["id"]) != fmt.Sprint(100+i) {
			t.Fatalf("answer %d arrived as id %s: the server saw the calls out of order or lost one", i, m["id"])
		}
		if m["error"] != nil {
			failed = append(failed, string(m["error"]))
		} else {
			ok++
		}
	}
	return ok, failed
}

// cachedClient fills the cache with one session and returns a second one that is still lazy.
func cachedClient(t *testing.T, env []string, flags ...string) *client {
	t.Helper()
	dir := t.TempDir()
	first := start(t, dir, nil)
	first.handshake("burst-first")
	first.close()
	c := start(t, dir, env, flags...)
	c.send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"burst","version":"1"}}}`)
	c.answer("1")
	c.send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	return c
}

func TestLazyStartBurstIsDeliveredCompletelyAndInOrder(t *testing.T) {
	for _, n := range []int{200, 500} {
		c := cachedClient(t, nil)
		ok, failed := burstCalls(t, c, n, 200, true)
		if ok != n {
			t.Fatalf("%d calls: %d answered, failures: %v", n, ok, failed[:min(3, len(failed))])
		}
		if got := strings.Count(c.serverLog(), "start\n"); got != 2 { // the cache-filling session and this one
			t.Fatalf("want two server starts in total, got %d", got)
		}
	}
}

func TestRunningServerThatReadsSlowlyKeepsAllCalls(t *testing.T) {
	c := cachedClient(t, []string{"FAKE_CALL_DELAY_MS=3"})
	ok, failed := burstCalls(t, c, 200, 1024, true)
	if ok != 200 {
		t.Fatalf("%d of 200 answered, failures: %v", ok, failed[:min(3, len(failed))])
	}
	if strings.Contains(c.stderr.String(), "queue is full") {
		t.Fatalf("the relay still reports a full queue: %s", c.stderr.String())
	}
}

func TestServerThatNeverReadsStillTimesOutCleanlyUnderABurst(t *testing.T) {
	c := cachedClient(t, []string{"FAKE_NEVER_READ=1"}, "--start-timeout", "1s")
	_, failed := burstCalls(t, c, 300, 1024, false)
	if len(failed) != 300 || !strings.Contains(failed[0], "timed out") {
		t.Fatalf("want 300 startup-timeout errors, got %d (first: %v)", len(failed), failed)
	}
}

func TestStartupQueueCountsTowardsBackpressure(t *testing.T) {
	r := &relay{}
	for i := 0; i < outboxHighLines; i++ {
		r.queue = append(r.queue, []byte("x"))
		r.queueBytes++
	}
	if !r.backlogged() {
		t.Fatal("lines queued for the handshake must pause the client too")
	}
	r.clearQueue()
	if r.backlogged() || r.queueBytes != 0 {
		t.Fatal("clearQueue must reset the count")
	}
}

func TestOutboxKeepsOrderAndAccountsBytes(t *testing.T) {
	r := &relay{childWrites: make(chan []byte, 1)}
	for i := 0; i < outboxHighLines; i++ {
		r.writeChildForTest(fmt.Sprint(i))
	}
	if !r.backlogged() {
		t.Fatal("a backlog of outboxHighLines lines must pause the client")
	}
	for i := 0; i < outboxHighLines; i++ {
		ch, line := r.nextWrite()
		ch <- line
		if want := fmt.Sprintf("%d\n", i); string(<-r.childWrites) != want {
			t.Fatalf("line %d out of order", i)
		}
		r.wrote()
	}
	if r.backlogged() || r.outboxBytes != 0 || r.outbox != nil {
		t.Fatalf("outbox not empty after draining: %d bytes", r.outboxBytes)
	}
	if ch, _ := r.nextWrite(); ch != nil {
		t.Fatal("nothing to send must disable the select arm")
	}
}
