// mcp-lazy starts a stdio MCP server only when a client actually needs it.
//
// It sits between an MCP client and a stdio MCP server:
//
//	mcp-lazy [flags] -- <command> [args...]
//
// The handshake (initialize) and the listings (tools/list and friends) are
// answered from a cache recorded on an earlier run. The real server is started
// on the first request that needs it, in this process's own environment and
// working directory, and is given the client's original initialize request.
// From then on mcp-lazy is a plain pipe in both directions.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"reflect"
	"sync"
	"time"
)

const version = "0.4.2"

// cacheSchema changes whenever the cache file layout changes.
const cacheSchema = 1

// The listings a client asks for right after the handshake.
var listMethods = map[string]bool{
	"tools/list":               true,
	"prompts/list":             true,
	"resources/list":           true,
	"resources/templates/list": true,
}

type message struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  json.RawMessage `json:"error,omitempty"`
}

func (m *message) hasID() bool { return len(m.ID) > 0 && string(m.ID) != "null" }

// entry is what one server answered for one protocol version.
type entry struct {
	Initialize json.RawMessage            `json:"initialize"`
	Lists      map[string]json.RawMessage `json:"lists"`
}

type cacheFile struct {
	Schema  int               `json:"schema"`
	Entries map[string]*entry `json:"entries"`
	// Before maps a request a client makes ahead of initialize (server/discover)
	// to the response the server gave, as {"result":...} or {"error":...}.
	Before map[string]json.RawMessage `json:"before,omitempty"`
}

type relay struct {
	command      []string
	cachePath    string // empty: no cache directory, run uncached
	cacheWarned  bool
	idleStop     time.Duration
	startTimeout time.Duration
	startTimer   *time.Timer
	startTick    <-chan time.Time
	discardChild bool
	log          func(string, ...any)
	wakeArgv     []string
	wakeInterval time.Duration
	wakeTimeout  time.Duration
	wakeResults  chan wakeResult
	probeRunning bool
	probeCancel  context.CancelFunc

	out   *bufio.Writer
	outMu sync.Mutex

	cache *cacheFile

	// Handshake as the client sent it, replayed to the server when it starts.
	initParams  json.RawMessage
	proto       string
	initialized bool

	// Server process.
	cmd         *exec.Cmd
	childIn     io.WriteCloser
	childWrites chan []byte
	outbox      [][]byte // lines for the server not yet handed to the writer; owned by the event loop
	outboxBytes int
	queueBytes  int // bytes in queue
	writeErrors chan error
	writeStop   chan struct{}
	stopping    bool
	running     bool
	starting    bool
	queue       [][]byte // client lines waiting for the server's handshake
	spawns      int
	initID      string
	checkIDs    map[string]string // internal request id -> listing method being verified

	inflight       map[string]string // client request id -> method, awaiting the server
	early          map[string]bool   // client request ids sent before initialize
	earlyRequests  map[string]message
	uncacheable    map[string]bool // client request ids whose listing answer must not be cached
	serverInflight map[string]bool // server request ids awaiting the client

	childLines chan []byte
	childDone  chan error
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "wrap-entry" {
		os.Exit(wrapEntryCommand(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "config" {
		os.Exit(configCommand(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "help" {
		os.Exit(helpCommand(os.Args[2:]))
	}
	fs := flag.NewFlagSet("mcp-lazy", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprint(os.Stderr, usageText, "\nflags:\n")
		fs.PrintDefaults()
	}
	cacheDir := fs.String("cache-dir", "", "directory for the recorded handshake (default: the user cache directory)")
	idleStop := fs.Duration("idle-stop", 0, "stop the server after this long without traffic; 0 keeps it running once started")
	startTimeout := fs.Duration("start-timeout", 60*time.Second, "maximum time for startup, initialization and internal list refresh; must be positive")
	check := fs.Bool("check", false, "initialize the server, record its listings and exit (JSON report on stdout)")
	showVersion := fs.Bool("version", false, "print the version and exit")
	verbose := fs.Bool("verbose", false, "log what mcp-lazy does to stderr")
	logFile := fs.String("log-file", "", "append what mcp-lazy does to this file")
	wakeCommand := fs.String("wake-command", "", "JSON argv of a predicate: exit 0 wakes, 1 sleeps, other exits are errors")
	wakeInterval := fs.Duration("wake-interval", 5*time.Second, "interval between wake predicate checks")
	wakeTimeout := fs.Duration("wake-timeout", time.Second, "maximum duration of one wake predicate")
	usageToStderr := fs.Usage
	fs.Usage = func() {} // parseFlags prints help to stdout and errors with their reason
	if code, done := parseFlags(fs, os.Args[1:], usageText); done {
		os.Exit(code)
	}
	fs.Usage = usageToStderr
	fs.SetOutput(os.Stderr)
	if *showVersion {
		fmt.Println("mcp-lazy", version)
		return
	}
	// An explicit CLI flag wins, even when the corresponding environment value is invalid.
	explicit := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { explicit[f.Name] = true })
	for name, variable := range map[string]string{
		"cache-dir": "MCP_LAZY_CACHE_DIR", "idle-stop": "MCP_LAZY_IDLE_STOP",
		"start-timeout": "MCP_LAZY_START_TIMEOUT", "log-file": "MCP_LAZY_LOG_FILE",
		"verbose":      "MCP_LAZY_VERBOSE",
		"wake-command": "MCP_LAZY_WAKE_COMMAND", "wake-interval": "MCP_LAZY_WAKE_INTERVAL", "wake-timeout": "MCP_LAZY_WAKE_TIMEOUT",
	} {
		if value, ok := os.LookupEnv(variable); ok && !explicit[name] {
			if err := fs.Set(name, value); err != nil {
				fmt.Fprintf(os.Stderr, "mcp-lazy: invalid %s: %v\n", variable, err)
				os.Exit(2)
			}
		}
	}
	if *startTimeout <= 0 || *idleStop < 0 || *wakeInterval <= 0 || *wakeTimeout <= 0 {
		fmt.Fprintln(os.Stderr, "mcp-lazy: start-timeout/wake-interval/wake-timeout must be positive and idle-stop must not be negative")
		os.Exit(2)
	}
	var wakeArgv []string
	if *wakeCommand != "" {
		var arguments []json.RawMessage
		valid := json.Unmarshal([]byte(*wakeCommand), &arguments) == nil && len(arguments) > 0
		for _, argument := range arguments {
			var value string
			if len(argument) == 0 || argument[0] != '"' || json.Unmarshal(argument, &value) != nil {
				valid = false
				break
			}
			wakeArgv = append(wakeArgv, value)
		}
		if !valid || len(wakeArgv) == 0 || wakeArgv[0] == "" {
			fmt.Fprintln(os.Stderr, "mcp-lazy: wake-command must be a JSON array of strings with a nonempty command")
			os.Exit(2)
		}
	}
	command := fs.Args()
	if len(command) == 0 {
		fmt.Fprintln(os.Stderr, "mcp-lazy: missing server command; put it after the flags: mcp-lazy [flags] -- <command> [args...]")
		fs.Usage()
		os.Exit(2)
	}
	if *logFile != "" { // invalid configuration exits 2 before the server starts
		f, err := os.OpenFile(*logFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			fmt.Fprintf(os.Stderr, "mcp-lazy: cannot open log file: %v\n", err)
			os.Exit(2)
		}
		f.Close()
	}
	// No shared temporary-directory fallback: another user could plant a cache there.
	dir := *cacheDir
	if dir == "" {
		if base, err := os.UserCacheDir(); err == nil {
			dir = filepath.Join(base, "mcp-lazy")
		}
	}
	if dir == "" && *check {
		fmt.Fprintln(os.Stderr, "mcp-lazy: --check needs a cache directory; no user cache directory is available, so set --cache-dir or MCP_LAZY_CACHE_DIR")
		os.Exit(2)
	}
	cachePath := ""
	if dir != "" {
		cachePath = filepath.Join(dir, cacheKey(command)+".json")
	}
	r := &relay{
		command:      command,
		cachePath:    cachePath,
		idleStop:     *idleStop,
		startTimeout: *startTimeout,
		wakeArgv:     wakeArgv, wakeInterval: *wakeInterval, wakeTimeout: *wakeTimeout,
		out:            bufio.NewWriter(os.Stdout),
		inflight:       map[string]string{},
		early:          map[string]bool{},
		earlyRequests:  map[string]message{},
		uncacheable:    map[string]bool{},
		serverInflight: map[string]bool{},
		checkIDs:       map[string]string{},
		childLines:     make(chan []byte, 64),
		childDone:      make(chan error, 1),
		log:            func(string, ...any) {},
	}
	if *verbose || *logFile != "" {
		r.log = func(format string, args ...any) {
			text := fmt.Sprintf("mcp-lazy[%d] %s "+format+"\n", append([]any{os.Getpid(), time.Now().UTC().Format("15:04:05.000")}, args...)...)
			if *verbose {
				os.Stderr.WriteString(text)
			}
			if *logFile != "" {
				if f, err := os.OpenFile(*logFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
					f.WriteString(text)
					f.Close()
				}
			}
		}
	}
	if cachePath == "" {
		const warning = "no user cache directory is available; running without a cache (set --cache-dir or MCP_LAZY_CACHE_DIR)"
		r.log("%s", warning)
		fmt.Fprintln(os.Stderr, "mcp-lazy:", warning)
	}
	r.cache = loadCache(r.cachePath)
	if *check {
		r.out = bufio.NewWriter(io.Discard)
		if err := r.runCheck(); err != nil {
			fmt.Fprintln(os.Stderr, "mcp-lazy: check failed:", err)
			os.Exit(1)
		}
		return
	}
	os.Exit(r.run(os.Stdin))
}

// cacheKey names the cache after the command and the files it runs, so that an
// upgraded server records a fresh handshake instead of serving a stale one.
func cacheKey(command []string) string {
	h := sha256.New()
	fmt.Fprintf(h, "schema=%d\n", cacheSchema)
	for i, arg := range command {
		fmt.Fprintf(h, "arg=%s\n", arg)
		path := arg
		if i == 0 {
			if found, err := exec.LookPath(arg); err == nil {
				path = found
			}
		}
		if abs, err := filepath.Abs(path); err == nil {
			if info, err := os.Stat(abs); err == nil && info.Mode().IsRegular() {
				fmt.Fprintf(h, "file=%s size=%d mtime=%d\n", abs, info.Size(), info.ModTime().UnixNano())
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil))[:32]
}

// loadCache treats the file as untrusted input: anything that is not what a relay writes is
// dropped, so the entry is learned again from the server.
func loadCache(path string) *cacheFile {
	fresh := &cacheFile{Schema: cacheSchema, Entries: map[string]*entry{}, Before: map[string]json.RawMessage{}}
	data, err := os.ReadFile(path)
	if err != nil {
		return fresh
	}
	var c cacheFile
	if json.Unmarshal(data, &c) != nil || c.Schema != cacheSchema || c.Entries == nil {
		return fresh
	}
	for key, e := range c.Entries {
		if e == nil || !jsonObject(e.Initialize) {
			delete(c.Entries, key)
			continue
		}
		for method, list := range e.Lists {
			if !listMethods[method] || !jsonObject(list) {
				delete(e.Lists, method)
			}
		}
	}
	for key, answer := range c.Before {
		if !jsonObject(answer) {
			delete(c.Before, key)
		}
	}
	if c.Before == nil {
		c.Before = map[string]json.RawMessage{}
	}
	return &c
}

func jsonObject(raw json.RawMessage) bool {
	var object map[string]json.RawMessage
	return json.Unmarshal(raw, &object) == nil && object != nil
}

// sameJSON compares two JSON texts by value. The cache file is re-encoded when it
// is written, so the bytes differ from what the server sent even when nothing changed.
func sameJSON(a, b json.RawMessage) bool {
	if len(a) == 0 || len(b) == 0 {
		return len(a) == len(b)
	}
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return bytes.Equal(a, b)
	}
	return reflect.DeepEqual(x, y)
}

// persistCache saves the cache for relay mode. A failure never stops the relay, but
// the first one is reported, because without a cache every session starts the server.
func (r *relay) persistCache() {
	if err := r.saveCache(); err != nil {
		r.log("cache not saved: %v", err)
		if !r.cacheWarned {
			r.cacheWarned = true
			fmt.Fprintf(os.Stderr, "mcp-lazy: cache not saved; the server will start in every session: %v\n", err)
		}
	}
}

func (r *relay) saveCache() error {
	if r.cachePath == "" { // no cache directory is available: relay runs uncached
		return nil
	}
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(r.cache); err != nil {
		return err
	}
	data := buffer.Bytes()
	dir := filepath.Dir(r.cachePath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil {
		os.Remove(tmp.Name())
		return werr
	}
	if cerr != nil {
		os.Remove(tmp.Name())
		return cerr
	}
	if err := os.Rename(tmp.Name(), r.cachePath); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

func (r *relay) entry() *entry {
	if r.proto == "" {
		return nil
	}
	return r.cache.Entries[r.proto]
}

func (r *relay) ensureEntry() *entry {
	e := r.cache.Entries[r.proto]
	if e == nil {
		e = &entry{Lists: map[string]json.RawMessage{}}
		r.cache.Entries[r.proto] = e
	}
	if e.Lists == nil {
		e.Lists = map[string]json.RawMessage{}
	}
	return e
}

func (r *relay) run(stdin io.Reader) int {
	clientLines := make(chan []byte, 64)
	clientDone := make(chan struct{})
	go func() {
		readLines(stdin, clientLines)
		close(clientLines)
		close(clientDone)
	}()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, shutdownSignals()...)
	defer signal.Stop(signals)
	defer r.endStartup()
	var wakeTick <-chan time.Time
	if len(r.wakeArgv) > 0 {
		ticker := time.NewTicker(r.wakeInterval)
		defer ticker.Stop()
		wakeTick = ticker.C
		r.wakeResults = make(chan wakeResult, 1)
		defer r.stopWakeProbe()
	}

	// A client that leaves while the answers to the handshake or a listing are still
	// pending must not throw the server's work away: wait for them, bounded by the
	// start timeout, so one early-leaving probe still fills the cache.
	var leaveTimer *time.Timer
	var leaveTick <-chan time.Time
	defer func() {
		if leaveTimer != nil {
			leaveTimer.Stop()
		}
	}()
	leave := func() bool {
		if leaveTick != nil || !r.pendingLearn() {
			r.stopChild()
			return true
		}
		r.log("client left; waiting up to %s for the pending answers to be recorded", r.startTimeout)
		r.detachClient()
		leaveTimer = time.NewTimer(r.startTimeout)
		leaveTick = leaveTimer.C
		return false
	}

	var idle <-chan time.Time
	var idleTimer *time.Timer
	touch := func() {
		if r.idleStop <= 0 {
			return
		}
		if idleTimer == nil {
			idleTimer = time.NewTimer(r.idleStop)
			idle = idleTimer.C
			return
		}
		idleTimer.Reset(r.idleStop)
	}

	for {
		if leaveTick != nil && !r.pendingLearn() {
			r.stopChild()
			return 0
		}
		in := clientLines
		if r.backlogged() {
			in = nil
		}
		sendCh, sendLine := r.nextWrite()
		select {
		case sendCh <- sendLine:
			r.wrote()
		case line, ok := <-in:
			if !ok {
				clientLines = nil
				continue
			}
			touch()
			r.fromClient(line)
		case line := <-r.childLines:
			touch()
			r.fromChild(line)
		case err := <-r.childDone:
			r.drainChild()
			r.childExited(err)
		case err := <-r.writeErrors:
			r.log("server input failed: %v", err)
			r.failInflight("mcp-lazy: the server exited or stopped accepting input")
			r.discardChild = true
			r.stopChild()
		case <-wakeTick:
			r.launchWakeProbe()
		case result := <-r.wakeResults:
			r.probeRunning = false
			if r.probeCancel != nil {
				r.probeCancel()
				r.probeCancel = nil
			}
			if result.err != nil {
				r.log("wake predicate failed: %v", result.err)
			}
			if result.wake && !r.running && r.initialized && len(r.initParams) > 0 {
				r.log("wake predicate matched; starting the server")
				if err := r.startChild(true); err != nil {
					r.log("wake startup failed: %v", err)
				}
			}
		case <-r.startTick:
			r.log("startup exceeded %s", r.startTimeout)
			r.failInflight("mcp-lazy: server startup timed out after " + r.startTimeout.String())
			r.clearQueue()
			r.checkIDs = map[string]string{}
			r.starting = false
			r.discardChild = true
			r.stopChild()
		case <-idle:
			if r.running && !r.starting && len(r.outbox) == 0 && len(r.inflight) == 0 && len(r.serverInflight) == 0 && r.entry() != nil {
				r.log("idle for %s, stopping the server", r.idleStop)
				r.stopChild()
			} else {
				touch()
			}
		case <-clientDone:
			// Lines already read are handled before leaving.
			for clientLines != nil {
				select {
				case line, ok := <-clientLines:
					if !ok {
						clientLines = nil
						break
					}
					r.fromClient(line)
				default:
					clientLines = nil
				}
			}
			clientDone = nil
			if leave() {
				return 0
			}
		case <-leaveTick:
			r.log("pending answers were not recorded within %s", r.startTimeout)
			r.stopChild()
			return 0
		case <-signals:
			if leave() {
				return 0
			}
		}
	}
}

// readLines sends every non-empty line of src. The caller closes dst if it wants to.
func readLines(src io.Reader, dst chan<- []byte) {
	reader := bufio.NewReaderSize(src, 1<<16)
	for {
		line, err := reader.ReadBytes('\n')
		if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
			dst <- trimmed
		}
		if err != nil {
			return
		}
	}
}

func (r *relay) toClient(line []byte) {
	r.outMu.Lock()
	defer r.outMu.Unlock()
	r.out.Write(line)
	r.out.WriteByte('\n')
	r.out.Flush()
}

func (r *relay) reply(id json.RawMessage, result json.RawMessage) {
	r.toClient([]byte(`{"jsonrpc":"2.0","id":` + string(id) + `,"result":` + string(result) + `}`))
}

func (r *relay) replyError(id json.RawMessage, text string) {
	quoted, _ := json.Marshal(text)
	r.toClient([]byte(`{"jsonrpc":"2.0","id":` + string(id) + `,"error":{"code":-32000,"message":` + string(quoted) + `}}`))
}

// plainListing reports whether a listing request asks for the first, unpaged page.
func plainListing(params json.RawMessage) bool {
	if len(params) == 0 || string(params) == "null" {
		return true
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(params, &fields) != nil {
		return false
	}
	for key, value := range fields {
		if key == "_meta" {
			continue
		}
		if key == "cursor" && string(value) == "null" {
			continue
		}
		return false
	}
	return true
}

func (r *relay) fromClient(line []byte) {
	var m message
	if line[0] != '{' || json.Unmarshal(line, &m) != nil {
		// A batch or something we cannot read: the server decides.
		r.forward(line, nil)
		return
	}
	if m.Method == "" {
		// A response to a request the server made.
		if m.hasID() {
			delete(r.serverInflight, string(m.ID))
		}
		if r.running {
			r.writeChild(line)
		}
		return
	}
	switch {
	case m.Method == "initialize" && m.hasID():
		r.initParams = m.Params
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		json.Unmarshal(m.Params, &params)
		r.proto = params.ProtocolVersion
		if e := r.entry(); e != nil && len(e.Initialize) > 0 && !r.running {
			r.log("handshake answered from the cache (protocol %s)", r.proto)
			r.reply(m.ID, e.Initialize)
			return
		}
		if r.running {
			r.log("handshake passed to the running server (protocol %s)", r.proto)
		} else {
			r.log("no recorded handshake for protocol %q, starting the server", r.proto)
		}
		r.forward(line, &m)
		if r.running {
			r.beginStartup()
		}
	case m.Method == "notifications/initialized":
		r.initialized = true
		if r.running && !r.starting {
			r.writeChild(line)
		}
		r.launchWakeProbe()
	case !r.running && m.Method == "ping" && m.hasID():
		r.reply(m.ID, json.RawMessage(`{}`))
	case !r.running && listMethods[m.Method] && m.hasID() && plainListing(m.Params) && r.cachedList(m.Method) != nil:
		r.reply(m.ID, r.cachedList(m.Method))
	case !r.running && !m.hasID():
		// A notification with no server to hear it (cancelled, roots changed, ...).
	case r.proto == "" && m.hasID():
		// Asked ahead of initialize: newer clients try server/discover first.
		answer := r.cache.Before[earlyKey(&m)]
		if len(answer) == 0 && m.Method == "server/discover" {
			candidate := r.cache.Before[unsupportedDiscoveryKey(&m)]
			if isMethodNotFound(candidate) {
				answer = candidate
			}
		}
		if len(answer) > 0 && !r.running {
			r.log("%s answered from the cache", m.Method)
			r.toClient([]byte(`{"jsonrpc":"2.0","id":` + string(m.ID) + `,` + string(answer[1:])))
			return
		}
		r.early[string(m.ID)] = true
		r.earlyRequests[string(m.ID)] = m
		r.forward(line, &m)
	default:
		r.forward(line, &m)
	}
}

// earlyKey names a request made ahead of initialize by its method and parameters.
func earlyKey(m *message) string {
	sum := sha256.Sum256(m.Params)
	return m.Method + ":" + hex.EncodeToString(sum[:8])
}

// Only a Method-not-found result is reusable across client version changes.
// Capabilities, client identity, protocol and every other parameter stay scoped.
func unsupportedDiscoveryKey(m *message) string {
	if m.Method != "server/discover" {
		return ""
	}
	var fields map[string]any
	decoder := json.NewDecoder(bytes.NewReader(m.Params))
	decoder.UseNumber()
	if decoder.Decode(&fields) != nil || fields == nil {
		return ""
	}
	if client, ok := fields["clientInfo"].(map[string]any); ok {
		delete(client, "version")
	}
	if meta, ok := fields["_meta"].(map[string]any); ok {
		if client, ok := meta["io.modelcontextprotocol/clientInfo"].(map[string]any); ok {
			delete(client, "version")
		}
	}
	canonical, _ := json.Marshal(fields)
	sum := sha256.Sum256(canonical)
	return "server/discover:unsupported:" + hex.EncodeToString(sum[:16])
}

func isMethodNotFound(answer json.RawMessage) bool {
	var result struct {
		Error *struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	return json.Unmarshal(answer, &result) == nil && result.Error != nil && result.Error.Code == -32601
}

func (r *relay) cachedList(method string) json.RawMessage {
	if e := r.entry(); e != nil {
		return e.Lists[method]
	}
	return nil
}

// forward hands a client line to the server, starting it first when needed.
func (r *relay) forward(line []byte, m *message) {
	if m != nil && m.hasID() && m.Method != "" {
		r.inflight[string(m.ID)] = m.Method
		if listMethods[m.Method] && !plainListing(m.Params) {
			r.uncacheable[string(m.ID)] = true
		}
	}
	if r.running && !r.starting {
		r.writeChild(line)
		return
	}
	if !r.running {
		// A server started lazily gets the client's handshake first. Without one
		// (the first run, or a request ahead of initialize) the lines pass as they are.
		replay := len(r.initParams) > 0 && !(m != nil && m.Method == "initialize")
		if err := r.startChild(replay); err != nil {
			r.log("cannot start the server: %v", err)
			r.failInflight("mcp-lazy: cannot start the server: " + err.Error())
			return
		}
		if !replay {
			r.writeChild(line)
			return
		}
	}
	r.queue = append(r.queue, line)
	r.queueBytes += len(line)
}

func (r *relay) startChild(replayHandshake bool) error {
	cmd := exec.Command(r.command[0], r.command[1:]...)
	configureProcess(cmd)
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	// Own the pipe so Wait cannot close it before the reader consumes final responses.
	stdout, output, err := os.Pipe()
	if err != nil {
		stdin.Close()
		return err
	}
	cmd.Stdout = output
	if err := cmd.Start(); err != nil {
		stdin.Close()
		stdout.Close()
		output.Close()
		return err
	}
	output.Close()
	r.spawns++
	r.cmd, r.childIn, r.running = cmd, stdin, true
	r.discardChild = false
	r.childWrites = make(chan []byte, 64)
	r.outbox, r.outboxBytes = nil, 0
	r.writeErrors = make(chan error, 1)
	r.writeStop = make(chan struct{})
	writes, errors, quit := r.childWrites, r.writeErrors, r.writeStop
	go func() {
		for {
			select {
			case <-quit:
				return
			case line := <-writes:
				if line == nil {
					stdin.Close()
					return
				}
				if _, err := stdin.Write(line); err != nil {
					select {
					case errors <- err:
					case <-quit:
					}
					return
				}
			}
		}
	}()
	// Each generation has its own channels; stale output cannot enter a new child.
	r.childLines = make(chan []byte, 64)
	r.childDone = make(chan error, 1)
	lines, done := r.childLines, r.childDone
	readDone := make(chan struct{})
	go func() {
		readLines(stdout, lines)
		stdout.Close()
		close(readDone)
	}()
	go func() {
		err := cmd.Wait()
		// A launcher may exit while its children still hold stdout open.
		killProcessGroup(cmd)
		select {
		case <-readDone:
		case <-time.After(250 * time.Millisecond):
			stdout.Close()
			<-readDone
		}
		done <- err
	}()
	r.beginStartup()
	r.log("server started (pid %d)", cmd.Process.Pid)
	if replayHandshake {
		r.starting = true
		r.initID = fmt.Sprintf("mcp-lazy-init-%d", r.spawns)
		r.writeChild([]byte(`{"jsonrpc":"2.0","id":"` + r.initID + `","method":"initialize","params":` + string(r.initParams) + `}`))
	}
	return nil
}

func (r *relay) writeChild(line []byte) {
	if r.childIn == nil || r.stopping {
		return
	}
	// The event loop hands the queue to the writer through a select arm, so a child that
	// does not read stdin never blocks the loop or the startup timer, and no request is dropped.
	copy := append(append([]byte{}, line...), '\n')
	r.outbox = append(r.outbox, copy)
	r.outboxBytes += len(copy)
}

// outboxHigh is the backlog at which the relay stops reading the client, as a full pipe would.
const (
	outboxHighLines = 4096
	outboxHighBytes = 8 << 20
)

func (r *relay) backlogged() bool {
	return len(r.outbox)+len(r.queue) >= outboxHighLines || r.outboxBytes+r.queueBytes >= outboxHighBytes
}

func (r *relay) clearQueue() {
	r.queue, r.queueBytes = nil, 0
}

// nextWrite is the select arm that feeds the writer: both are nil while there is nothing to send.
func (r *relay) nextWrite() (chan<- []byte, []byte) {
	if len(r.outbox) == 0 || r.childWrites == nil {
		return nil, nil
	}
	return r.childWrites, r.outbox[0]
}

func (r *relay) wrote() {
	r.outboxBytes -= len(r.outbox[0])
	r.outbox[0] = nil
	r.outbox = r.outbox[1:]
	if len(r.outbox) == 0 {
		r.outbox = nil
	}
}

func (r *relay) fromChild(line []byte) {
	if r.discardChild {
		return
	}
	var m message
	if line[0] != '{' || json.Unmarshal(line, &m) != nil {
		r.toClient(line)
		return
	}
	if m.Method != "" {
		if m.hasID() {
			r.serverInflight[string(m.ID)] = true
		}
		r.toClient(line)
		return
	}
	if !m.hasID() {
		r.toClient(line)
		return
	}
	var id string
	if json.Unmarshal(m.ID, &id) == nil {
		if r.starting && id == r.initID {
			r.handshakeDone(&m)
			return
		}
		if method, ok := r.checkIDs[id]; ok {
			delete(r.checkIDs, id)
			r.verifyList(method, &m)
			r.finishStartupIfReady()
			return
		}
	}
	key := string(m.ID)
	method, known := r.inflight[key]
	delete(r.inflight, key)
	skip := r.uncacheable[key]
	delete(r.uncacheable, key)
	if r.early[key] {
		delete(r.early, key)
		r.learnEarly(line, &m)
	} else if known && len(m.Result) > 0 {
		r.learn(method, m.Result, skip)
	}
	r.toClient(line)
	r.finishStartupIfReady()
}

// learnEarly records the answer to a request made ahead of initialize.
func (r *relay) learnEarly(line []byte, m *message) {
	var request message
	for id, pending := range r.earlyRequests {
		if id == string(m.ID) {
			request = pending
			delete(r.earlyRequests, id)
		}
	}
	if request.Method == "" {
		return
	}
	var answer []byte
	switch {
	case len(m.Result) > 0:
		answer = []byte(`{"result":` + string(m.Result) + `}`)
	case len(m.Error) > 0:
		answer = []byte(`{"error":` + string(m.Error) + `}`)
	default:
		return
	}
	key := earlyKey(&request)
	if !sameJSON(r.cache.Before[key], answer) {
		r.cache.Before[key] = answer
		r.persistCache()
	}
	if stable := unsupportedDiscoveryKey(&request); stable != "" {
		if isMethodNotFound(answer) {
			r.cache.Before[stable] = answer
		} else {
			delete(r.cache.Before, stable)
		}
		r.persistCache()
	}
}

// learn records what the server answered, for the next run.
func (r *relay) learn(method string, result json.RawMessage, skip bool) {
	if r.proto == "" {
		return
	}
	switch {
	case method == "initialize":
		e := r.ensureEntry()
		if !sameJSON(e.Initialize, result) {
			e.Initialize = append(json.RawMessage{}, result...)
			e.Lists = map[string]json.RawMessage{}
			r.persistCache()
		}
	case listMethods[method] && !skip && r.entry() != nil:
		var page struct {
			NextCursor *string `json:"nextCursor"`
		}
		if json.Unmarshal(result, &page) != nil || (page.NextCursor != nil && *page.NextCursor != "") {
			return
		}
		e := r.ensureEntry()
		if !sameJSON(e.Lists[method], result) {
			e.Lists[method] = append(json.RawMessage{}, result...)
			r.persistCache()
		}
	}
}

// handshakeDone runs when a lazily started server has answered the replayed initialize.
func (r *relay) handshakeDone(m *message) {
	r.starting = false
	if len(m.Result) == 0 {
		r.log("the server refused the replayed handshake")
		r.failInflight("mcp-lazy: the server refused the handshake")
		r.clearQueue()
		r.discardChild = true
		r.stopChild()
		return
	}
	e := r.ensureEntry()
	changed := !sameJSON(e.Initialize, m.Result)
	if changed {
		r.log("the server's handshake differs from the recorded one, recording the new one")
		e.Initialize = append(json.RawMessage{}, m.Result...)
		r.persistCache()
	}
	r.writeChild([]byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`))
	// Check the listings the client was served from the cache against the real ones.
	for method := range e.Lists {
		id := fmt.Sprintf("mcp-lazy-check-%d-%s", r.spawns, method)
		r.checkIDs[id] = method
		quoted, _ := json.Marshal(method)
		r.writeChild([]byte(`{"jsonrpc":"2.0","id":"` + id + `","method":` + string(quoted) + `}`))
	}
	for _, line := range r.queue {
		r.writeChild(line)
	}
	r.clearQueue()
	r.finishStartupIfReady()
}

var listChanged = map[string]string{
	"tools/list":               "notifications/tools/list_changed",
	"prompts/list":             "notifications/prompts/list_changed",
	"resources/list":           "notifications/resources/list_changed",
	"resources/templates/list": "notifications/resources/list_changed",
}

func (r *relay) verifyList(method string, m *message) {
	e := r.entry()
	if e == nil || len(m.Result) == 0 || sameJSON(e.Lists[method], m.Result) {
		return
	}
	r.log("%s differs from the recorded one, telling the client", method)
	var page struct {
		NextCursor *string `json:"nextCursor"`
	}
	if json.Unmarshal(m.Result, &page) == nil && (page.NextCursor == nil || *page.NextCursor == "") {
		e.Lists[method] = append(json.RawMessage{}, m.Result...)
	} else {
		delete(e.Lists, method)
	}
	r.persistCache()
	r.toClient([]byte(`{"jsonrpc":"2.0","method":"` + listChanged[method] + `"}`))
}

func (r *relay) drainChild() {
	for {
		select {
		case line := <-r.childLines:
			r.fromChild(line)
		default:
			return
		}
	}
}

func (r *relay) childExited(err error) {
	r.log("server exited (%v)", err)
	r.endStartup()
	if r.writeStop != nil {
		close(r.writeStop)
		r.writeStop = nil
	}
	r.childWrites, r.writeErrors = nil, nil
	r.outbox, r.outboxBytes = nil, 0
	r.running, r.starting, r.cmd, r.childIn = false, false, nil, nil
	r.clearQueue()
	r.checkIDs = map[string]string{}
	r.serverInflight = map[string]bool{}
	r.failInflight("mcp-lazy: the server exited before answering")
}

func (r *relay) failInflight(text string) {
	for id := range r.inflight {
		r.replyError(json.RawMessage(id), text)
	}
	r.inflight = map[string]string{}
	r.uncacheable = map[string]bool{}
	r.early = map[string]bool{}
	r.earlyRequests = map[string]message{}
}

// stopChild closes the server's input, waits briefly, then ends it.
func (r *relay) stopChild() {
	if !r.running || r.cmd == nil || r.stopping {
		return
	}
	r.stopping = true
	defer func() { r.stopping = false }()
	r.endStartup()
	cmd := r.cmd
	if r.discardChild {
		// Lines for a server whose calls were already failed are not delivered; closing the pipe
		// unblocks a writer stuck on a server that does not read.
		r.outbox, r.outboxBytes = nil, 0
		r.childIn.Close()
	} else {
		// Graceful: hand over what fits, then close the channel; the writer drains it in order and
		// closes stdin itself. shortcut: lines beyond the channel's 64 slots are dropped, only reachable after the client left.
		for len(r.outbox) > 0 && len(r.childWrites) < cap(r.childWrites) {
			r.childWrites <- r.outbox[0]
			r.wrote()
		}
		r.outbox, r.outboxBytes = nil, 0
		if r.childWrites != nil {
			close(r.childWrites)
			r.childWrites = nil
		}
	}
	if r.waitChild(250 * time.Millisecond) {
		return
	}
	terminateProcessGroup(cmd)
	if r.waitChild(500 * time.Millisecond) {
		return
	}
	killProcessGroup(cmd)
	if !r.waitChild(time.Second) {
		// Do not restart while a generation has not been reaped.
		r.log("server did not exit after SIGKILL")
		os.Exit(1)
	}
}

// pendingLearn reports whether the running server still owes an answer that
// would be recorded in the cache: the handshake or a plain first-page listing.
func (r *relay) pendingLearn() bool {
	if !r.running {
		return false
	}
	if r.starting || len(r.checkIDs) != 0 || len(r.early) != 0 {
		return true
	}
	for id, method := range r.inflight {
		if method == "initialize" || (listMethods[method] && !r.uncacheable[id]) {
			return true
		}
	}
	return false
}

// detachClient drops what the server would still send to a client that is gone.
func (r *relay) detachClient() {
	r.outMu.Lock()
	defer r.outMu.Unlock()
	r.out = bufio.NewWriter(io.Discard)
}

func (r *relay) beginStartup() {
	if r.startTick != nil {
		return
	}
	r.startTimer = time.NewTimer(r.startTimeout)
	r.startTick = r.startTimer.C
}

func (r *relay) endStartup() {
	if r.startTimer != nil {
		r.startTimer.Stop()
	}
	r.startTimer, r.startTick = nil, nil
}

func (r *relay) finishStartupIfReady() {
	if r.starting || len(r.checkIDs) != 0 || len(r.early) != 0 {
		return
	}
	for _, method := range r.inflight {
		if method == "initialize" {
			return
		}
	}
	r.endStartup()
}

// waitChild keeps passing the server's remaining output on while it waits for the exit.
func (r *relay) waitChild(limit time.Duration) bool {
	timeout := time.After(limit)
	for {
		select {
		case line := <-r.childLines:
			r.fromChild(line)
		case err := <-r.childDone:
			r.drainChild()
			r.childExited(err)
			return true
		case <-timeout:
			return false
		}
	}
}
