package main

// writeChildForTest queues a line the way writeChild does, without a running server.
func (r *relay) writeChildForTest(line string) {
	r.outbox = append(r.outbox, []byte(line+"\n"))
	r.outboxBytes += len(line) + 1
}
