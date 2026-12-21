package loop

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/SARTHAK2511/GoHand/internal/auth"
	"github.com/SARTHAK2511/GoHand/internal/bashtool"
	"github.com/SARTHAK2511/GoHand/internal/calltrace"
	"github.com/SARTHAK2511/GoHand/internal/compaction"
	"github.com/SARTHAK2511/GoHand/internal/jsonx"
	"github.com/SARTHAK2511/GoHand/internal/progress"
	"github.com/SARTHAK2511/GoHand/internal/providers/common"
	"github.com/SARTHAK2511/GoHand/internal/pyx"
	"github.com/SARTHAK2511/GoHand/internal/textutil"
)

// Agent is class Agent of agent.py, minus the interactive interfaces (UI observer, hooks, inbox, switch_api).
type Agent struct {
	host                        *Host // only the embedded Manager path
	h, logDir, stateDir, outDir string

	cfg           *jsonx.Object
	prompt        string
	items         []any
	transcriptSha string
	savedLen      int
	savedBytes    int
	editedPending bool
	contextEst    *int64 // the estimated context after an edit, until a request reports usage
	notes         []string
	stateLoaded   bool
	meta          *jsonx.Object

	pendingSummaries []string

	mu        sync.Mutex // _cancel_lock
	cancelled bool
	cancelCh  chan struct{}
	proc      *bashtool.Proc
	resp      io.Closer
	abort     func()
	steer     func(string) bool

	// Interactive pieces (see interactive.go): the display callback, the human-side bash hooks, the snapshot gate and
	// the queued messages. Nil/empty in the headless runtime.
	observer     func(kind string, data *jsonx.Object)
	preBashHook  func(cmd string) string
	postBashHook func(cmd string, rc int, dur float64)
	toolsGate    *Gate
	inbox        []queued
	inboxMu      sync.Mutex

	Steerable       bool // an interface someone types into (never in the headless runtime)
	wsOff           bool
	noStreamOptions bool
	responseStarted bool
	lastTransport   string

	trace       *calltrace.Trace
	req         *int64 // the request being sent in this attempt (trace number)
	summary     string
	compacting  bool
	summaryReq  *view
	reqEnds     []int
	retryWaited float64

	LogToStderr bool
	Stderr      io.Writer
	user        string
	provider    Provider
	toolSpecs   []any
	srcHashFn   func() string
}

// view is the object a provider sees as "agent": the real one, or the compaction's SummaryRequest that isolates
// the request input while sharing cancellation, transports and accounting with it.
type view struct {
	a  *Agent
	ov *viewOverride
}

type viewOverride struct {
	cfg    *jsonx.Object
	items  []any
	prompt string
	tools  []any
	ends   []int
}

func (v *view) cfg() *jsonx.Object {
	if v.ov != nil {
		return v.ov.cfg
	}
	return v.a.cfg
}
func (v *view) items() []any {
	if v.ov != nil {
		return v.ov.items
	}
	return v.a.items
}
func (v *view) prompt() string {
	if v.ov != nil {
		return v.ov.prompt
	}
	return v.a.prompt
}
func (v *view) tools() []any {
	if v.ov != nil {
		return v.ov.tools
	}
	return v.a.tools()
}
func (v *view) requestEnds() []int {
	if v.ov != nil {
		return v.ov.ends
	}
	return v.a.reqEnds
}
func (v *view) setRequestEnds(e []int) {
	if v.ov != nil {
		v.ov.ends = e
		return
	}
	v.a.reqEnds = e
}

func newMeta() *jsonx.Object {
	return obj(
		"turn", int64(0), "t0", now(), "status", "running", "finish_summary", nil, "model_calls", int64(0),
		"input_tokens", int64(0), "cached_tokens", int64(0), "cache_write_tokens", int64(0), "output_tokens", int64(0),
		"reasoning_tokens", int64(0),
		"cost_usd", 0.0,
		"last_context_tokens", int64(0), "model_latency_s", 0.0, "throttle_waits", int64(0), "throttle_wait_s", 0.0,
		"tool_calls", int64(0), "bash_calls", int64(0), "patches", int64(0), "images", int64(0),
		"restarts", int64(0), "crashes", int64(0), "transcript_edits", int64(0), "config_reloads", int64(0), "prompt_reloads", int64(0),
		"src_hash", "", "transcript_sha", "", "version", Version, "cost_known", true,
		"session_id", uuid4hex(), "auth", nil,
	)
}

func uuid4hex() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return hex.EncodeToString(b[:])
}

// NewAgent is Agent.__init__(root).
func NewAgent(root string) (*Agent, error) {
	a := &Agent{h: root, LogToStderr: true, Stderr: os.Stderr, cancelCh: make(chan struct{})}
	a.logDir = filepath.Join(root, "log")
	a.stateDir = filepath.Join(root, ".state")
	a.outDir = filepath.Join(a.logDir, "outputs")
	for _, d := range []string{a.logDir, a.stateDir, a.outDir} {
		if err := os.MkdirAll(d, 0o777); err != nil {
			return nil, err
		}
	}
	a.cfg = DefaultConfig()
	a.meta = newMeta()
	t, err := calltrace.New(calltrace.TraceDir(root))
	if err != nil {
		return nil, err
	}
	a.trace = t
	a.user = getUser()
	a.provider, _ = GetProvider(nil)
	a.srcHashFn = func() string { // the code running now is what is on disk: the session's src/ if it has one
		if st, err := os.Stat(filepath.Join(root, "src")); err == nil && st.IsDir() {
			return srcHash(filepath.Join(root, "src"))
		}
		return execHash()
	}
	return a, nil
}

// srcHash is src_hash(src): sha256 over every file under src (sorted by path parts, __pycache__ skipped), each
// contributing its relative path and its bytes.
func srcHash(src string) string {
	type ent struct {
		parts []string
		path  string
	}
	var files []ent
	_ = filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil || p == src {
			return nil
		}
		rel, _ := filepath.Rel(src, p)
		parts := strings.Split(rel, string(filepath.Separator))
		if st, serr := os.Stat(p); serr == nil && st.Mode().IsRegular() {
			for _, x := range parts {
				if x == "__pycache__" {
					return nil
				}
			}
			files = append(files, ent{parts, p})
		}
		return nil
	})
	sort.Slice(files, func(i, j int) bool {
		a, b := files[i].parts, files[j].parts
		for k := 0; k < len(a) && k < len(b); k++ {
			if a[k] != b[k] {
				return a[k] < b[k]
			}
		}
		return len(a) < len(b)
	})
	h := sha256.New()
	for _, f := range files {
		h.Write([]byte(strings.Join(f.parts, "/")))
		b, err := os.ReadFile(f.path)
		if err != nil {
			panic(err)
		}
		h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func execHash() string {
	p, err := os.Executable()
	if err != nil {
		return ""
	}
	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	_, _ = io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil))
}

func (a *Agent) tools() []any {
	if a.toolSpecs == nil {
		a.toolSpecs = ToolSpecs(a.user)
	}
	return a.toolSpecs
}

func (a *Agent) baseView() *view { return &view{a: a} }

// Meta access (the values are jsonx numbers; a counter stays an int, a float stays a float).
func (a *Agent) metaInt(k string) int64 {
	switch x := get(a.meta, k).(type) {
	case int64:
		return x
	case float64:
		return int64(x)
	case bool:
		if x {
			return 1
		}
	}
	return 0
}
func (a *Agent) metaFloat(k string) float64 {
	switch x := get(a.meta, k).(type) {
	case int64:
		return float64(x)
	case float64:
		return x
	}
	return 0
}
func (a *Agent) addInt(k string, n int64) {
	switch x := get(a.meta, k).(type) {
	case float64:
		a.meta.Set(k, x+float64(n))
	default:
		a.meta.Set(k, a.metaInt(k)+n)
	}
}

// ---- files -------------------------------------------------------------------------------------------------- //

func (a *Agent) log(msg string) {
	line := time.Now().Format("15:04:05") + " " + msg
	if f, err := os.OpenFile(filepath.Join(a.logDir, "harness.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o666); err == nil {
		_, _ = f.WriteString(line + "\n")
		f.Close()
	} else {
		panic(err)
	}
	if a.LogToStderr {
		fmt.Fprintln(a.Stderr, line)
	}
	a.observe("log", "message", msg)
}

func (a *Agent) journal(kind string, kv ...any) {
	rec := obj("ts", pyRound(now(), 3), "turn", a.metaInt("turn"), "kind", kind)
	for i := 0; i+1 < len(kv); i += 2 {
		rec.Set(kv[i].(string), kv[i+1])
	}
	f, err := os.OpenFile(filepath.Join(a.logDir, "journal.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o666)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	if _, err := f.WriteString(dumpsU(rec) + "\n"); err != nil {
		panic(err)
	}
}

// ---- control ------------------------------------------------------------------------------------------------- //

func (a *Agent) isCancelled() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cancelled
}

func (a *Agent) resetCancel() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancelled {
		a.cancelled = false
		a.cancelCh = make(chan struct{})
	}
}

func (a *Agent) setAbort(fn func()) {
	a.mu.Lock()
	a.abort = fn
	c := a.cancelled
	a.mu.Unlock()
	if h := a.host; h != nil && !a.compacting && h.RequestAbort != nil && h.Pending != nil && h.RequestAbort(fn) {
		h.interrupted = true
	}
	if fn != nil && c {
		fn()
	}
}

func (a *Agent) setResp(c io.Closer) {
	a.mu.Lock()
	a.resp = c
	a.mu.Unlock()
}

// Cancel stops the running turn: cut the model response, kill the running command.
func (a *Agent) Cancel() {
	a.mu.Lock()
	if !a.cancelled {
		a.cancelled = true
		close(a.cancelCh)
	}
	proc, resp, abort := a.proc, a.resp, a.abort
	a.mu.Unlock()
	if proc != nil {
		proc.Kill()
	}
	if abort != nil {
		abort()
	} else if resp != nil {
		_ = resp.Close()
	}
}

// KillProc kills the running command's process group (the interrupt path).
func (a *Agent) KillProc() {
	a.mu.Lock()
	p := a.proc
	a.mu.Unlock()
	if p != nil {
		p.Kill()
	}
}

func (a *Agent) checkCancel() error {
	if a.isCancelled() {
		return &Cancelled{}
	}
	return nil
}

func (a *Agent) sleep(seconds float64) error {
	a.mu.Lock()
	ch := a.cancelCh
	a.mu.Unlock()
	t := time.NewTimer(time.Duration(seconds * float64(time.Second)))
	defer t.Stop()
	select {
	case <-ch:
		return &Cancelled{}
	case <-t.C:
		return nil
	}
}

// onStream is Agent._on_stream: every streamed event passes through here.
func (a *Agent) onStream(kind string, data *jsonx.Object) error {
	if err := a.checkCancel(); err != nil {
		return err
	}
	if a.compacting {
		return nil
	}
	switch {
	case kind == "response.reasoning_summary_text.delta":
		d := get(data, "delta")
		if truthy(d) {
			a.summary += str(d)
		}
	case kind == "response.reasoning_summary_part.done" && a.summary != "":
		a.traceNote("summary", "text", a.summary)
		a.pendingSummaries = append(a.pendingSummaries, textutil.Prefix(a.summary, 20000))
		a.summary = ""
	}
	a.observe("stream", "event", kind, "data", data)
	return nil
}

func (a *Agent) traceNote(kind string, kv ...any) {
	f := jsonx.NewObject()
	for i := 0; i+1 < len(kv); i += 2 {
		f.Set(kv[i].(string), kv[i+1])
	}
	if err := a.trace.Note(a.req, kind, f); err != nil {
		panic(err)
	}
}

func (a *Agent) fallbackHTTP(detail string) {
	a.wsOff = true
	message := "Falling back from WebSockets to HTTPS transport."
	a.log(message + " " + detail)
	a.observe("transport_fallback", "message", message, "detail", textutil.Prefix(detail, 2000))
}

// sending is called by the provider with the request exactly as it is about to go out.
func (a *Agent) sending(body *jsonx.Object, key string, points []int) {
	if a.host != nil && a.host.RequestStart != nil {
		a.host.RequestStart(a.contextBudget())
	}
	if a.host != nil && a.host.Trace != nil {
		a.host.traceBody = jsonx.MustMarshal(body, jsonx.Compact)
	}
	n, err := a.trace.Request(body, key, a.metaInt("turn"), points)
	if err != nil {
		panic(err)
	}
	a.req = &n
}

func (a *Agent) outcome(ok bool, kv ...any) {
	if a.req != nil {
		f := jsonx.NewObject()
		for i := 0; i+1 < len(kv); i += 2 {
			f.Set(kv[i].(string), kv[i+1])
		}
		if err := a.trace.Response(*a.req, ok, f); err != nil {
			panic(err)
		}
	}
}

// ---- config / prompt ------------------------------------------------------------------------------------------ //

func (a *Agent) loadConfig() {
	p := filepath.Join(a.h, "config.json")
	raw, err := os.ReadFile(p)
	if err != nil {
		if !os.IsNotExist(err) {
			panic(err)
		}
		raw, err = writeJSON(p, DefaultConfig())
		if err != nil {
			panic(err)
		}
	}
	data, msg := a.parseConfig(raw)
	if msg != "" {
		a.notes = append(a.notes, "[harness] config.json is not valid JSON ("+msg+"); the previous settings stay in effect.")
		return
	}
	cfg := DefaultConfig()
	data.Each(func(k string, v any) bool { cfg.Set(k, v); return true })
	if !truthy(get(data, "api_key_env")) {
		// Not DEFAULT_CONFIG's OPENAI_API_KEY for a config that names none: key_env() decides, by the address.
		cfg.Set("api_key_env", nil)
	}
	a.cfg = cfg
}

func (a *Agent) parseConfig(raw []byte) (*jsonx.Object, string) {
	text, ok := decodeUTF8(raw)
	if !ok {
		return nil, "'utf-8' codec can't decode the file"
	}
	v, err := jsonx.Unmarshal(text)
	if err != nil {
		return nil, pyJSONError(err, text)
	}
	d, isObj := v.(*jsonx.Object)
	if !isObj {
		return nil, "config.json must be a JSON object"
	}
	if _, err := compaction.Validate(get(d, "compaction")); err != nil {
		return nil, err.Error()
	}
	if pu, has := d.Get("progress_updates"); has {
		if _, isBool := pu.(bool); !isBool {
			return nil, "progress_updates must be true or false"
		}
	}
	return d, ""
}

func decodeUTF8(raw []byte) (string, bool) {
	if !utf8Valid(raw) {
		return "", false
	}
	return string(raw), true
}

func (a *Agent) loadPrompt() {
	p := filepath.Join(a.h, "prompt.md")
	raw, err := os.ReadFile(p)
	if err != nil {
		if !os.IsNotExist(err) {
			panic(err)
		}
		raw = []byte("You are a coding agent.\n")
		if err := os.WriteFile(p, raw, 0o666); err != nil {
			panic(err)
		}
	}
	text := pyx.DecodeReplace(raw)
	if !utf8Valid(raw) {
		panic(&pyx.Error{Type: "UnicodeDecodeError", Msg: "prompt.md is not valid UTF-8"})
	}
	text = strings.ReplaceAll(text, "{transcript_path}", filepath.Join(a.h, "transcript.json"))
	text = strings.ReplaceAll(text, "{image_part}", a.provider.ImagePart())
	a.prompt = text
	if get(a.cfg, "progress_updates") == true {
		a.prompt += progress.Prompt
	}
}

func (a *Agent) appendNote(text string) { a.provider.AddNote(a, text) }

func (a *Agent) flushNotes() {
	if len(a.notes) > 0 {
		a.appendNote(strings.Join(a.notes, "\n"))
		a.notes = nil
	}
}

func (a *Agent) repairToolPairs() int {
	added := a.provider.PairCalls(&a.items, NoResult)
	if added > 0 {
		a.notes = append(a.notes, fmt.Sprintf("[harness] %d tool call(s) had no result because the agent process stopped "+
			"before they returned; each got an error result. Re-run them if still needed.", added))
		a.journal("tool_result_repair", "added", int64(added))
		a.saveTranscript(true)
		a.saveMeta()
	}
	return added
}

// handleRefusal ends the turn for a response a safety classifier stopped; "" when it is not a refusal.
func (a *Agent) handleRefusal(resp *jsonx.Object) (string, bool) {
	var details any = get(resp, "refusal")
	output := get(resp, "output")
	if details == nil {
		if l, ok := output.([]any); ok {
			for _, it := range l {
				io, _ := it.(*jsonx.Object)
				if get(io, "type") == "message" {
					content, _ := get(io, "content").([]any)
					for _, part := range content {
						if get(part.(*jsonx.Object), "type") == "refusal" {
							details = obj("type", "refusal")
							break
						}
					}
				}
				if details != nil {
					break
				}
			}
		}
	}
	if details == nil {
		return "", false
	}
	var category any
	if d, ok := details.(*jsonx.Object); ok {
		category = get(d, "category")
	}
	n := int64(pyLen(output))
	a.journal("refusal", "details", details, "discarded_blocks", n)
	a.traceNote("refusal", "category", category, "discarded_blocks", n)
	cat := "unknown"
	if truthy(category) {
		cat = str(category)
	}
	a.log("classifier refusal [" + cat + "] on " + str(get(a.cfg, "model")) + ": stopped")
	text := "the model's safety classifier declined this turn"
	if truthy(category) {
		text += " (" + str(category) + ")"
	}
	return text + "; nothing from that response was kept or run", true
}

func pyLen(v any) int {
	switch x := v.(type) {
	case []any:
		return len(x)
	case *jsonx.Object:
		return x.Len()
	case string:
		return textutil.Len(x)
	}
	return 0
}

// ---- transcript ------------------------------------------------------------------------------------------------ //

func (a *Agent) saveTranscript(good bool) {
	a.meta.Set("transcript_edit_pending", a.editedPending)
	items := a.items
	if items == nil {
		items = []any{}
	}
	raw, err := writeJSON(filepath.Join(a.h, "transcript.json"), obj("items", items))
	if err != nil {
		panic(err)
	}
	a.savedBytes = len(raw)
	a.transcriptSha = sha(raw)
	a.savedLen = len(a.items)
	a.meta.Set("transcript_sha", a.transcriptSha)
	// An edited transcript becomes "last good" only once the API has accepted it; a crashed turn never does.
	if good && !a.editedPending {
		if err := copyFile(filepath.Join(a.h, "transcript.json"), filepath.Join(a.stateDir, "transcript.last_good.json")); err != nil {
			panic(err)
		}
	}
}

func copyFile(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o666)
}

// itemsOf is data["items"] if data is a dict else data; the error is the text of Python's exception.
func itemsOf(data any) ([]any, string) {
	var v any = data
	if d, ok := data.(*jsonx.Object); ok {
		x, has := d.Get("items")
		if !has {
			return nil, "'items'"
		}
		v = x
	}
	l, ok := v.([]any)
	if !ok {
		return nil, `expected {"items": [ {...}, ... ]}`
	}
	for _, i := range l {
		if _, ok := i.(*jsonx.Object); !ok {
			return nil, `expected {"items": [ {...}, ... ]}`
		}
	}
	return l, ""
}

func (a *Agent) loadTranscriptIfEdited(when string) {
	p := filepath.Join(a.h, "transcript.json")
	raw, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return
		}
		panic(err)
	}
	if sha(raw) == a.transcriptSha {
		return
	}
	var tail []any
	if a.savedLen < len(a.items) {
		tail = a.items[a.savedLen:]
	}
	var items []any
	text, ok := decodeUTF8(raw)
	msg := ""
	if !ok {
		msg = "'utf-8' codec can't decode the file"
	} else if data, err := jsonx.Unmarshal(text); err != nil {
		msg = pyJSONError(err, text)
	} else {
		items, msg = itemsOf(data)
	}
	if msg != "" {
		a.notes = append(a.notes, "[harness] transcript.json was edited but could not be loaded ("+msg+"); the previous transcript is used.")
		a.transcriptSha = sha(raw)
		return
	}
	before := a.savedLen
	var old []any
	if before <= len(a.items) {
		old = a.items[:before]
	} else {
		old = a.items
	}
	if err := a.trace.Edit(a.metaInt("turn"), when, old, items); err != nil {
		panic(err)
	}
	a.items = append(append([]any{}, items...), tail...)
	a.transcriptSha = sha(raw)
	a.editedPending = true
	a.addInt("transcript_edits", 1)
	kept := ""
	if len(tail) > 0 {
		kept = fmt.Sprintf("; the %d items of the current turn were appended after them", len(tail))
	}
	a.notes = append(a.notes, fmt.Sprintf("[harness] loaded your edited transcript.json (%d -> %d items%s).", before, len(items), kept))
	t0 := int64(0)
	if a.contextEst != nil && *a.contextEst != 0 {
		t0 = *a.contextEst
	} else {
		t0 = a.metaInt("last_context_tokens")
	}
	est, hasEst, i0, i1 := EstimateTokens(t0, old, items)
	if hasEst {
		a.contextEst = &est
	} else {
		a.contextEst = nil
	}
	var viewed any
	if when != "between turns" {
		if v := ViewedImages(old, items); v != nil {
			viewed = v
		}
	}
	var tb, ta any
	if t0 != 0 {
		tb = t0
	}
	if hasEst {
		ta = est
	}
	a.journal("transcript_edit", "when", when, "items_before", int64(before), "items_after", int64(len(items)), "tail", int64(len(tail)),
		"bytes_before", int64(a.savedBytes), "bytes_after", int64(len(raw)), "tokens_before", tb, "tokens_after_est", ta,
		"images_before", i0, "images_after", i1, "viewed", viewed)
	a.observe("transcript_edit", "when", when, "before", int64(before), "after", int64(len(items)), "bytes_before", int64(a.savedBytes),
		"bytes_after", int64(len(raw)), "tokens_before", tb, "tokens_after_est", ta, "images_before", i0, "images_after", i1,
		"viewed", viewed)
}

func (a *Agent) saveMeta() {
	a.meta.Set("elapsed_s", pyRound(now()-a.metaFloat("t0"), 1))
	if _, err := writeJSON(filepath.Join(a.stateDir, "meta.json"), a.meta); err != nil {
		panic(err)
	}
}

// loadState resumes after a restart. Returns true when a previous state existed.
func (a *Agent) loadState() bool {
	mv, err := readJSON(filepath.Join(a.stateDir, "meta.json"), nil)
	if err != nil {
		panic(err)
	}
	meta, _ := mv.(*jsonx.Object)
	if meta == nil || meta.Len() == 0 {
		if mv != nil && !truthy(mv) {
			return false
		}
		if meta == nil {
			if mv == nil {
				return false
			}
			panic(&pyx.Error{Type: "TypeError", Msg: "meta.json is not an object"})
		}
		return false
	}
	meta.Each(func(k string, v any) bool { a.meta.Set(k, v); return true })
	a.editedPending = truthy(get(a.meta, "transcript_edit_pending"))
	p := filepath.Join(a.h, "transcript.json")
	if _, err := os.Stat(p); err == nil {
		raw, err := os.ReadFile(p)
		if err != nil {
			panic(err)
		}
		var items []any
		ok := false
		if text, valid := decodeUTF8(raw); valid {
			if data, err := jsonx.Unmarshal(text); err == nil {
				if d, isObj := data.(*jsonx.Object); isObj {
					if l, has := d.Get("items"); has {
						if ll, isList := l.([]any); isList {
							items, ok = ll, true
						}
					}
				}
			}
		}
		if ok {
			a.items = items
			a.transcriptSha = sha(raw)
		} else {
			good, err := os.ReadFile(filepath.Join(a.stateDir, "transcript.last_good.json"))
			if err != nil {
				panic(err)
			}
			data, err := jsonx.UnmarshalBytes(good)
			if err != nil {
				panic(err)
			}
			l, _ := itemsOf(data)
			a.items = l
			a.transcriptSha = ""
		}
		a.savedLen = len(a.items)
	}
	return true
}

// ---- model ----------------------------------------------------------------------------------------------------- //

// planSigns: whether the ChatGPT sign-in signs this config's calls.
func planSigns(cfg *jsonx.Object) bool {
	prov := RESPONSES
	if v := get(cfg, "provider"); truthy(v) {
		prov = str(v)
	}
	if prov != RESPONSES {
		return false
	}
	mode := "auto"
	if v := get(cfg, "auth"); truthy(v) {
		mode = str(v)
	}
	if mode != "auto" {
		return mode == "chatgpt"
	}
	def, _ := GetProvider(RESPONSES)
	base := def.APIBase()
	if v := get(cfg, "api_base"); truthy(v) {
		base = str(v)
	}
	if strings.TrimRight(base, "/") != strings.TrimRight(def.APIBase(), "/") {
		return false
	}
	if env := get(cfg, "api_key_env"); truthy(env) && str(env) != def.APIKeyEnv() && APIKey(str(env)) != "" {
		return false
	}
	ok, err := auth.NewStore("").HasLogin()
	if err != nil {
		panic(err)
	}
	return ok
}

// credentials is the secret for the next call and which credential it is.
func (a *Agent) credentials(force bool) (string, string, error) {
	if a.host != nil {
		if a.host.ChatGPT != nil {
			token, err := a.host.ChatGPT(force)
			if err != nil || token == "" {
				a.host.failure = errors.New("ChatGPT sign-in unavailable or changed; check manager harness status")
				return "", "", &auth.NeedLogin{Msg: a.host.failure.Error()}
			}
			return token, "chatgpt", nil
		}
		return a.host.Key, "api_key", nil
	}
	if a.provider.Name() == COPILOT {
		return "", "copilot", nil
	}
	mode := "auto"
	if v := get(a.cfg, "auth"); truthy(v) {
		mode = str(v)
	}
	if mode == "google" {
		t, err := auth.GoogleToken(force)
		return t, "google", err
	}
	if planSigns(a.cfg) {
		t, err := auth.NewStore("").AccessToken(force, 60*time.Second)
		return t, "chatgpt", err
	}
	if mode == "auto" || mode == "api_key" {
		if key := APIKey(KeyEnv(a.cfg, a.provider)); key != "" {
			return key, "api_key", nil
		}
	}
	return "", "none", nil
}

func (a *Agent) retryLimit(key string) int {
	v := get(a.cfg, key)
	def := get(DefaultConfig(), key)
	if v == nil {
		v = def
	}
	n, err := asInt(v)
	if err != nil {
		panic(err)
	}
	if n < 0 {
		n = 0
	}
	if n > 100 {
		n = 100
	}
	return int(n)
}

// backoff waits wait seconds before another attempt; false when the legacy retry_budget_s cap is exhausted.
func (a *Agent) backoff(wait float64, reason string, attempt int, status *int, detail, layer string, maxRetries *int) (bool, error) {
	if b := get(a.cfg, "retry_budget_s"); b != nil {
		f, err := asFloat(b)
		if err != nil {
			panic(err)
		}
		if a.retryWaited+wait > f {
			return false, nil
		}
	}
	a.log(fmt.Sprintf("model call failed (%s); retrying in %ss (%s retry %d)", reason, fmtG(wait), layer, attempt+1))
	var st, mr any
	if status != nil {
		st = int64(*status)
	}
	if maxRetries != nil {
		mr = int64(*maxRetries)
	}
	a.observe("retry", "reason", reason, "status", st, "wait_s", wait, "attempt", int64(attempt+1),
		"detail", textutil.Prefix(detail, 2000), "layer", layer, "max_retries", mr,
		"retry_at", float64(time.Now().UnixNano())/1e9+wait, "waiting_for_network", layer == "connection")
	if err := a.sleep(wait); err != nil {
		return false, err
	}
	a.retryWaited += wait
	if status != nil && (*status == 429 || *status >= 500) {
		a.addInt("throttle_waits", 1)
		a.meta.Set("throttle_wait_s", a.metaFloat("throttle_wait_s")+wait)
	}
	return true, nil
}

func (a *Agent) sendOnce(token, kind string) (*jsonx.Object, error) {
	t1 := now()
	a.req, a.summary = nil, ""
	a.pendingSummaries = nil
	a.responseStarted = false
	a.lastTransport = "http"
	v := a.summaryReq
	if v == nil {
		v = a.baseView()
	}
	out, err := a.provider.Send(v, token, kind)
	err = normalize(err)
	if h := a.host; h != nil && h.Trace != nil {
		var status int
		var response string
		var he *common.HTTPStatusError
		if err == nil {
			status = 200
			response = jsonx.MustMarshal(out, jsonx.Compact)
		} else if errors.As(err, &he) {
			status = he.Status
		}
		h.Trace(h.traceBody, response, status, int64((now()-t1)*1000))
		h.traceBody = ""
	}
	if err != nil {
		var status, code any
		switch e := err.(type) {
		case *common.HTTPStatusError:
			status = int64(e.Status)
		case *common.StreamFailure:
			code = e.Code
		}
		a.outcome(false, "latency_s", pyRound(now()-t1, 3), "error_type", pyClassName(err), "status", status, "code", code,
			"error", errBody(err))
		return nil, err
	}
	lat := now() - t1
	out.Set("_latency_s", lat)
	kv := []any{"latency_s", pyRound(lat, 3), "status", get(out, "status"), "output", get(out, "output"), "usage", get(out, "usage")}
	for _, k := range []string{"incomplete_details", "refusal", "stop_reason"} {
		if v := get(out, k); truthy(v) {
			kv = append(kv, k, v)
		}
	}
	a.outcome(true, kv...)
	for _, s := range a.pendingSummaries {
		a.journal("reasoning", "text", s)
	}
	a.pendingSummaries = nil
	return out, nil
}

func (a *Agent) sendRequest(token, kind string) (*jsonx.Object, error) {
	limit := a.retryLimit("request_max_retries")
	if a.host != nil {
		limit = 1
	}
	for attempt := 0; attempt <= limit; attempt++ {
		if err := a.checkCancel(); err != nil {
			return nil, err
		}
		out, err := a.sendOnce(token, kind)
		if a.host != nil && a.host.interrupted {
			return out, err
		}
		if err == nil {
			return out, nil
		}
		var hse *common.HTTPStatusError
		if errors.As(err, &hse) {
			if a.host != nil && (hse.Status != 503 || hse.RetryAfter != nil && (*hse.RetryAfter > 10 || *hse.RetryAfter < 0)) {
				return nil, err
			}
			me := NewModelError(hse.Status, hse.Body)
			if a.host != nil && me.needsLogin() {
				return nil, err
			}
			// Some servers report an overflow as a 5xx; resending cannot make it fit.
			if hse.Status < 500 || NonRetryableCodes[me.Code] || overflow(me.Status, me.Code, me.Body) || attempt == limit {
				return nil, err
			}
			wait := RetryDelay(attempt)
			if hse.RetryAfter != nil {
				wait = *hse.RetryAfter
			}
			if a.host != nil && a.host.Activity != nil {
				a.host.Activity("Provider unavailable (503) · retrying once")
			}
			st := hse.Status
			ok, serr := a.backoff(wait, fmt.Sprintf("HTTP %d", hse.Status), attempt, &st, ErrorDetail(me.Body), "request", &limit)
			if serr != nil {
				return nil, serr
			}
			if !ok {
				return nil, a.gaveUp(me, false)
			}
			continue
		}
		if a.host != nil {
			return nil, err
		}
		n := classify(err, a.responseStarted)
		if n == nil {
			return nil, err
		}
		if cerr := a.checkCancel(); cerr != nil {
			return nil, cerr
		}
		if !n.networkError() {
			return nil, err
		}
		if n.sslVerify {
			return nil, NewModelError(0, connectionProblem(err, a.responseStarted))
		}
		if a.responseStarted {
			return nil, &common.StreamInterrupted{Msg: connectionProblem(err, a.responseStarted)}
		}
		local := refusedHere(err, get(a.cfg, "api_base"))
		if local && attempt >= LocalRefusedTries-1 {
			return nil, a.gaveUp(err, true)
		}
		if attempt == limit {
			return nil, err
		}
		reqMax := limit
		if local {
			reqMax = minInt(limit, 2)
		}
		ok, serr := a.backoff(RetryDelay(attempt), connectionProblem(err, a.responseStarted), attempt, nil, "", "request", &reqMax)
		if serr != nil {
			return nil, serr
		}
		if !ok {
			return nil, a.gaveUp(err, false)
		}
	}
	panic("request retry loop exhausted")
}

func (a *Agent) gaveUp(last error, local bool) *ModelError {
	waited := "after retrying for " + fmtF(a.retryWaited, 0) + "s"
	var err *ModelError
	var me *ModelError
	switch {
	case errors.As(last, &me):
		err = NewModelError(me.Status, me.Body)
	case local:
		base := ""
		if v := get(a.cfg, "api_base"); truthy(v) {
			base = str(v)
		}
		where := base
		if u, perr := urlParse(base); perr == nil {
			where = u.Host
			if where == "" {
				where = u.Path
			}
		}
		err = NewModelError(0, "nothing is listening at "+where+" (the connection was refused). "+
			"That address is on this machine: start the server there (a gateway such as LiteLLM, "+
			"or Ollama), or point api_base at the right port. Not retried for longer, because "+
			"waiting does not start a server")
		err.Cause = "nothing is listening at the local address"
	default:
		err = NewModelError(0, connectionProblem(last, a.responseStarted))
		err.Cause = connectionCause(last, a.responseStarted)
	}
	err.RetriedS = a.retryWaited
	a.log("model call failed " + waited + ": " + err.Error())
	return err
}

// FailureText is failure_text(): a failed model call in words the person can act on.
func (a *Agent) FailureText(exc *ModelError) string {
	host := hostOf(get(a.cfg, "api_base"))
	if host == "" {
		host = "the service"
	}
	detail := exc.Body
	if exc.Status != 0 {
		detail = ErrorDetail(exc.Body)
	}
	// a sentence ends with a full stop, unless it ends with a link, which the stop would break when clicked
	if !(strings.HasSuffix(detail, ".") || strings.HasSuffix(detail, "!") || strings.HasSuffix(detail, "?")) && !reURLTail.MatchString(detail) {
		detail += "."
	}
	chatgpt := get(a.meta, "auth") == "chatgpt"
	env := KeyEnv(a.cfg, a.provider)
	retried := ""
	if exc.RetriedS != 0 {
		retried = ", still after retrying for " + fmtF(exc.RetriedS, 0) + "s"
	}
	status := exc.Status
	switch {
	case status == 0:
		return "No answer from " + host + retried + ": " + detail
	case status == 401 && a.provider.Name() == COPILOT:
		return "GitHub Copilot sign-in was not accepted. Run `freehand login copilot` to sign in again."
	case status == 401:
		if !chatgpt && env == "" {
			return host + " asked for an API key and none was sent (HTTP 401): " + detail + " Name the variable that " +
				`holds the key for this address with --api-key-env (or "api_key_env" in config.json).`
		}
		var fix string
		if chatgpt {
			fix = "Run `freehand login` to sign in again."
		} else {
			fix = "Check the key in $" + env + ", or save a new one with `freehand login`."
		}
		what := "API key"
		if chatgpt {
			what = "ChatGPT sign-in"
		}
		return host + " did not accept the " + what + " (HTTP 401): " + detail + " " + fix
	case status == 402 || exc.Code == "insufficient_quota":
		return fmt.Sprintf("%s says the account has no credit or quota left (HTTP %d): %s", host, status, detail)
	case status == 403:
		return host + " refused the request (HTTP 403): " + detail
	case status == 404:
		return host + " does not know the model " + str(get(a.cfg, "model")) + " or the address (HTTP 404): " + detail + " " +
			"Pick another model with /model, or check api_base."
	case status == 413:
		return "The request is too large for " + host + " (HTTP 413): " + detail
	case status == 429:
		return host + " is limiting requests from this account (HTTP 429)" + retried + ": " + detail
	case status >= 500:
		return fmt.Sprintf("%s is failing (HTTP %d)%s: %s", host, status, retried, detail)
	case status == 200:
		return host + " sent a reply that could not be read" + retried + ": " + detail
	}
	return fmt.Sprintf("%s answered HTTP %d: %s", host, status, detail)
}

func (a *Agent) callModel() (*jsonx.Object, error) {
	forceRefresh, refreshed := false, false
	unreadable, retries, connRetries := 0, 0, 0
	limit := a.retryLimit("stream_max_retries")
	a.retryWaited = 0
	var last error
	for {
		if err := a.checkCancel(); err != nil {
			return nil, err
		}
		var retryAfter *float64
		var status *int
		detail := ""
		var reason string
		token, kind, err := a.credentials(forceRefresh)
		if err != nil {
			var nl *auth.NeedLogin
			var ae *auth.AuthError
			switch {
			case errors.As(err, &nl):
				if h := a.host; h != nil && h.ChatGPT != nil && h.RecoverAuth != nil && h.RecoverAuth(0, false) {
					// A fresh login must pass the original account check. Don't force
					// rotation of a credential the operator just renewed.
					h.failure = nil
					forceRefresh, refreshed = false, false
					continue
				}
				return nil, err
			case errors.As(err, &ae):
				if cerr := a.checkCancel(); cerr != nil {
					return nil, cerr
				}
				if retries >= limit {
					return nil, a.gaveUp(err, false)
				}
				ok, serr := a.backoff(RetryDelay(retries), "sign-in refresh: "+err.Error(), retries, nil, "", "stream", &limit)
				if serr != nil {
					return nil, serr
				}
				if !ok {
					return nil, a.gaveUp(err, false)
				}
				retries++
				continue
			}
			return nil, err
		}
		forceRefresh = false
		a.meta.Set("auth", kind)
		resp, err := a.sendRequest(token, kind)
		if a.host != nil && a.host.interrupted {
			return resp, err
		}
		if err == nil {
			return resp, nil
		}
		var hse *common.HTTPStatusError
		var sf *common.StreamFailure
		var si *common.StreamInterrupted
		var cn *Cancelled
		switch {
		case isJSONError(err):
			if cerr := a.checkCancel(); cerr != nil {
				return nil, cerr
			}
			unreadable++
			me := NewModelError(200, "the API returned a response that could not be parsed ("+err.Error()+")")
			last = me
			if unreadable > 1 {
				return nil, me
			}
			reason = "the response could not be read"
			st := 200
			status = &st
		case errors.As(err, &hse):
			if cerr := a.checkCancel(); cerr != nil {
				return nil, cerr
			}
			me := NewModelError(hse.Status, hse.Body)
			last = me
			if hse.Status == 401 && (kind == "chatgpt" || kind == "google") && !refreshed {
				refreshed, forceRefresh = true, true
				continue
			}
			if h := a.host; h != nil && me.needsLogin() {
				if h.RecoverAuth != nil && !a.responseStarted && h.RecoverAuth(me.Status, me.rejectedGrant()) {
					refreshed = false
					continue
				}
				return nil, me
			}
			if NonRetryableCodes[me.Code] {
				return nil, me
			}
			rateLimit := me.Code == "rate_limit_exceeded" || me.Code == "rate_limit_error"
			if !(hse.Status == 408 || hse.Status == 409 || (hse.Status == 429 && rateLimit) ||
				((hse.Status == 429 || hse.Status >= 500) && hse.RetryAfter != nil)) {
				return nil, a.gaveUp(me, false)
			}
			retryAfter = hse.RetryAfter
			st := hse.Status
			status = &st
			reason, detail = fmt.Sprintf("HTTP %d", hse.Status), ErrorDetail(hse.Body)
		case errors.As(err, &sf):
			if cerr := a.checkCancel(); cerr != nil {
				return nil, cerr
			}
			code, _ := sf.Code.(string)
			st := 200
			if code == UsageLimitCode {
				st = 429
			}
			me := NewModelError(st, sf.Body)
			last = me
			if (code != "" && NonRetryableCodes[code]) || ImageInputError(sf.Body) || overflow(me.Status, me.Code, me.Body) ||
				(a.editedPending && me.RejectsTranscriptEdit()) {
				return nil, me
			}
			retryAfter = sf.RetryAfter
			if (code == "server_overloaded" || code == "policy_capacity_unavailable") && retryAfter == nil {
				return nil, me
			}
			status = &st
			reason = "the stream failed (" + sfCode(sf) + ")"
			detail = ErrorDetail(sf.Body)
		case errors.As(err, &si):
			if cerr := a.checkCancel(); cerr != nil {
				return nil, cerr
			}
			last = err
			reason = connectionProblem(err, a.responseStarted)
			detail = err.Error()
		case errors.As(err, &cn):
			return nil, err
		default:
			n := classify(err, a.responseStarted)
			if n == nil {
				if cerr := a.checkCancel(); cerr != nil {
					return nil, cerr
				}
				return nil, err
			}
			if cerr := a.checkCancel(); cerr != nil {
				return nil, cerr
			}
			last = err
			reason = connectionProblem(err, a.responseStarted)
			if refusedHere(err, get(a.cfg, "api_base")) {
				return nil, a.gaveUp(err, true)
			}
			if !n.networkError() {
				return nil, err
			}
			// Timeouts have a bounded stream budget; a lost network can recover without a new user turn.
			if n.connectionFailure() && a.unboundedConn() {
				wait := ConnectionRetryDelayS * float64(uint(1)<<uint(minInt(connRetries, 4)))
				if wait > 60 {
					wait = 60
				}
				ok, serr := a.backoff(wait, reason, connRetries, nil, reason, "connection", nil)
				if serr != nil {
					return nil, serr
				}
				if !ok {
					return nil, a.gaveUp(last, false)
				}
				connRetries++
				continue
			}
		}
		if cerr := a.checkCancel(); cerr != nil {
			return nil, cerr
		}
		if retries >= limit {
			if a.lastTransport == "websocket" && !a.wsOff {
				if retryAfter != nil {
					ok, serr := a.backoff(*retryAfter, reason, retries, status, detail, "stream", &limit)
					if serr != nil {
						return nil, serr
					}
					if !ok {
						break
					}
				}
				d := detail
				if d == "" {
					d = reason
				}
				a.fallbackHTTP(d)
				retries = 0
				continue
			}
			break
		}
		wait := RetryDelay(retries)
		if retryAfter != nil {
			wait = *retryAfter
		}
		ok, serr := a.backoff(wait, reason, retries, status, detail, "stream", &limit)
		if serr != nil {
			return nil, serr
		}
		if !ok {
			break
		}
		retries++
	}
	return nil, a.gaveUp(last, false)
}

func sfCode(sf *common.StreamFailure) string {
	if truthy(sf.Code) {
		return str(sf.Code)
	}
	return "None"
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// account books one response's usage, cost and journal line.
func (a *Agent) account(resp *jsonx.Object) {
	u, _ := get(resp, "usage").(*jsonx.Object)
	intOf := func(o *jsonx.Object, k string) int64 {
		v := get(o, k)
		if !truthy(v) {
			return 0
		}
		n, err := asInt(v)
		if err != nil {
			panic(err)
		}
		return n
	}
	inp := intOf(u, "input_tokens")
	det, _ := get(u, "input_tokens_details").(*jsonx.Object)
	cached := intOf(det, "cached_tokens")
	written := intOf(det, "cache_write_tokens")
	out := intOf(u, "output_tokens")
	odet, _ := get(u, "output_tokens_details").(*jsonx.Object)
	reasoning := intOf(odet, "reasoning_tokens")
	priced := str(get(a.cfg, "model"))
	var pr *jsonx.Object
	if p, ok := get(a.cfg, "pricing_per_token").(*jsonx.Object); ok && truthy(p) {
		pr = p
	} else if p, ok := Pricing(BaseModel(priced)); ok && a.host == nil {
		pr = p
	} else if a.host == nil {
		pr = cachedPricing(priced)
	}
	var cost float64
	hasCost := false
	reported := get(u, "cost_usd")
	_, isInt := reported.(int64)
	_, isFloat := reported.(float64)
	_, isBool := reported.(bool)
	switch {
	case pr != nil && truthy(pr):
		c, err := Cost(pr, inp, cached, written, out)
		if err != nil {
			panic(err)
		}
		cost, hasCost = c, true
	case isInt || isFloat || isBool:
		f, _ := asFloat(reported)
		cost, hasCost = f, true
	default:
		a.meta.Set("cost_known", false)
	}
	m := a.meta
	a.addInt("model_calls", 1)
	if a.host != nil {
		if inp > 0 {
			a.addInt("manager_input_samples", 1)
		}
		if out > 0 {
			a.addInt("manager_output_samples", 1)
		}
		_, measured := get(resp, "_manager_cached").(int64)
		if a.host.Protocol == RESPONSES && det != nil {
			_, measured = get(det, "cached_tokens").(int64)
		}
		if measured && inp > 0 && cached >= 0 && cached <= inp {
			a.addInt("manager_cache_samples", 1)
		}
	}
	a.addInt("input_tokens", inp)
	a.addInt("cached_tokens", cached)
	a.meta.Set("cache_write_tokens", a.metaInt("cache_write_tokens")+written)
	a.addInt("output_tokens", out)
	a.addInt("reasoning_tokens", reasoning)
	m.Set("cost_usd", pyRound(a.metaFloat("cost_usd")+cost, 6))
	m.Set("last_context_tokens", inp)
	a.contextEst = nil
	lat := 0.0
	if v := get(resp, "_latency_s"); truthy(v) {
		lat, _ = asFloat(v)
	}
	m.Set("model_latency_s", pyRound(a.metaFloat("model_latency_s")+lat, 1))
	kv := []any{"request", reqVal(a.req), "model", get(resp, "model"), "request_model", priced}
	if a.compacting {
		kv = append(kv, "purpose", "compaction")
	}
	var costV any
	if hasCost {
		costV = pyRound(cost, 6)
	}
	kv = append(kv, "status", get(resp, "status"), "input_tokens", inp, "cached_tokens", cached, "cache_write_tokens", written,
		"output_tokens", out, "reasoning_tokens", reasoning, "cost_usd", costV,
		"latency_s", pyRound(lat, 1), "incomplete", get(resp, "incomplete_details"))
	a.journal("model_call", kv...)
}

func reqVal(r *int64) any {
	if r == nil {
		return nil
	}
	return *r
}

// ---- compaction -------------------------------------------------------------------------------------------------- //

func (a *Agent) compactionContext() compaction.Context {
	return compaction.Context{Items: a.items, Model: get(a.cfg, "model"), Provider: a.provider.Name(), Prompt: a.prompt,
		Tools: a.tools(), CompactionUsage: get(a.meta, "compaction_usage")}
}

func (a *Agent) compactionEvent(kind string, kv ...any) {
	a.journal(kind, kv...)
	a.observe(kind, kv...)
}

type compactProvider struct{ p Provider }

func (c compactProvider) Name() string                  { return c.p.Name() }
func (c compactProvider) ToResponses(items []any) []any { return c.p.ToResponses(items) }

func (a *Agent) compactContext(force bool) (bool, error) {
	if a.host != nil && !a.host.Compact && !a.host.Fallback {
		return false, nil
	}
	opts, err := compaction.SettingsFor(a.cfg)
	if err != nil {
		panic(&pyx.Error{Type: "ValueError", Msg: err.Error()})
	}
	before := compaction.ContextTokens(a.compactionContext())
	// Off, compaction is still a last resort at the window's edge.
	ropts := opts
	if !opts.Enabled {
		ropts.Threshold = nil
	}
	limit := compaction.Threshold(a.cfg, ropts)
	if !force && (limit == nil || before <= *limit) {
		return false, nil
	}
	prepared := compaction.Prepare(a.items, opts.KeepRecent)
	if prepared == nil {
		return false, nil
	}
	if err := a.checkCancel(); err != nil {
		return false, err
	}
	original, originalCfg := a.items, a.cfg
	lastContext := get(a.meta, "last_context_tokens")
	contextEst := a.contextEst
	originalSha := a.transcriptSha
	reason := "threshold"
	if force {
		reason = "overflow"
	} else if !opts.Enabled {
		reason = "fallback"
	}
	a.observe("compaction_start", "tokens_before", before, "reason", reason)
	summary, ferr, cerr := a.summarize(prepared, originalCfg, lastContext, contextEst)
	if cerr != nil {
		return false, cerr
	}
	if ferr != "" {
		a.compactionEvent("compaction_failed", "error", ferr)
		return false, nil
	}
	if err := a.checkCancel(); err != nil {
		return false, err
	}
	replacement := append([]any{a.provider.User([]any{obj("type", "input_text", "text", compaction.Prefix+summary+compaction.Suffix)})},
		prepared.Kept...)
	if summary == "" || compaction.Estimate(replacement) >= compaction.Estimate(original) {
		a.compactionEvent("compaction_failed", "error", "the summary would not reduce the context")
		return false, nil
	}
	// A concurrent transcript edit must win over the summary of the old version.
	a.loadTranscriptIfEdited("before the call")
	if a.transcriptSha != originalSha {
		a.compactionEvent("compaction_failed", "error", "the transcript changed while summarizing; kept the edit")
		return false, nil
	}
	archive := filepath.Join(a.outDir, fmt.Sprintf("compaction-%04d-%s.json", a.metaInt("turn"), uuid4hex()[:8]))
	if _, err := writeJSON(archive, obj("items", original)); err != nil {
		panic(err)
	}
	if err := a.trace.Edit(a.metaInt("turn"), "compaction", original, replacement); err != nil {
		panic(err)
	}
	a.items = replacement
	if a.host != nil {
		a.host.recordEdit("compact", original, replacement, original)
		if a.host.History != nil {
			a.appendNote(a.host.historyNotice())
		}
		a.host.changed = true
	}
	a.reqEnds = nil
	a.meta.Delete("compaction_usage")
	est := compaction.ContextTokens(a.compactionContext())
	a.contextEst = &est
	a.editedPending = true
	a.saveTranscript(true)
	a.saveMeta()
	a.compactionEvent("compaction", "tokens_before", before, "estimated_tokens_after", est,
		"old_items", int64(len(original)), "new_items", int64(len(replacement)), "archive", archive,
		"reason", reason, "fallback", !opts.Enabled)
	return true, nil
}

// summarize is the try/except/finally block of compact_context: the summary text, the failure text when the
// compaction failed (the error is kept out of model context), or a Cancelled error.
func (a *Agent) summarize(prepared *compaction.Prepared, originalCfg *jsonx.Object, lastContext any, contextEst *int64) (summary, failure string, cancelled error) {
	defer func() {
		a.compacting = false
		a.summaryReq = nil
		a.meta.Set("last_context_tokens", lastContext)
		a.contextEst = contextEst
		a.saveMeta()
	}()
	fail := func(err error) {
		var me *ModelError
		if errors.As(err, &me) {
			failure = a.FailureText(me)
		} else {
			failure = err.Error()
		}
	}
	a.compacting = true
	req := newSummaryRequest(a)
	a.summaryReq = req
	type task struct {
		messages []any
		previous string
		split    bool
	}
	tasks := []task{{prepared.History, prepared.Previous, false}}
	if len(prepared.Prefix) > 0 {
		tasks = append(tasks, task{prepared.Prefix, "", true})
	}
	var parts []string
	for _, t := range tasks {
		if len(t.messages) == 0 && t.previous == "" {
			continue
		}
		content := compaction.Prompt(t.messages, compactProvider{a.provider}, t.previous, t.split)
		req.ov.items = []any{a.provider.User([]any{obj("type", "input_text", "text", content)})}
		cap := int64(16384)
		if v := get(originalCfg, "max_output_tokens"); truthy(v) {
			n, err := asInt(v)
			if err != nil {
				panic(err)
			}
			cap = n
		}
		if w := get(originalCfg, "context_window"); truthy(w) {
			wn, err := asInt(w)
			if err != nil {
				panic(err)
			}
			c2 := wn - int64(compaction.Estimate(req.ov.items)) - int64(compaction.Estimate(req.ov.prompt)) - 1024
			if c2 < cap {
				cap = c2
			}
		}
		if cap < 256 {
			fail(&ValueError{"not enough context space to generate a summary"})
			return
		}
		extra := jsonx.NewObject()
		if re, ok := get(originalCfg, "request_extra").(*jsonx.Object); ok && truthy(re) {
			extra = copyObj(re)
		}
		for _, key := range []string{"tools", "tool_choice", "parallel_tool_calls", "messages", "input", "system",
			"instructions", "max_tokens", "max_completion_tokens", "max_output_tokens", "response_format", "text"} {
			extra.Delete(key)
		}
		c := copyObj(originalCfg)
		c.Set("max_output_tokens", cap)
		c.Set("mid_turn_steering", "off")
		c.Set("parallel_tool_calls", true)
		c.Set("request_extra", extra)
		req.ov.cfg = c
		resp, err := a.callModel()
		if err != nil {
			var cn *Cancelled
			var me *ModelError
			var nl *auth.NeedLogin
			var ve *ValueError
			switch {
			case errors.As(err, &cn):
				cancelled = err
				return
			case errors.As(err, &me), errors.As(err, &nl), errors.As(err, &ve), isOSError(err):
				fail(err)
				return
			}
			panic(err)
		}
		a.account(resp)
		a.meta.Set("last_context_tokens", lastContext)
		a.contextEst = contextEst
		_, calls, reply := a.provider.Digest(resp, false)
		refusal := get(resp, "refusal")
		bad := get(resp, "status") != "completed" || len(calls) > 0 || pyx.Strip(reply) == "" || truthy(refusal) || get(resp, "stop_reason") == "refusal"
		if !bad {
			if out, ok := get(resp, "output").([]any); ok {
				for _, item := range out {
					io, ok := item.(*jsonx.Object)
					if !ok {
						continue
					}
					cl, _ := get(io, "content").([]any)
					for _, p := range cl {
						if po, ok := p.(*jsonx.Object); ok && get(po, "type") == "refusal" {
							bad = true
						}
					}
				}
			}
		}
		if bad {
			fail(&ValueError{"the summary was empty, incomplete, refused, or contained tool calls"})
			return
		}
		prefix := ""
		if t.split {
			prefix = "## Current Task (Early Messages)\n"
		}
		parts = append(parts, prefix+pyx.Strip(reply))
	}
	summary = strings.Join(parts, "\n\n")
	return
}

// ---- tools ---------------------------------------------------------------------------------------------------------- //

func (a *Agent) outPath(k int) string {
	return filepath.Join(a.outDir, fmt.Sprintf("t%03d_c%d.txt", a.metaInt("turn"), k))
}

func (a *Agent) toolBash(args *jsonx.Object, k int) (string, error) {
	for g := a.toolsGate; g != nil && !g.Wait(200*time.Millisecond); { // no command before the snapshot it could be undone to
		if err := a.checkCancel(); err != nil {
			return "", err
		}
	}
	outfile := a.outPath(k)
	env := map[string]string{}
	for _, kv := range os.Environ() {
		if i := strings.Index(kv, "="); i > 0 {
			env[kv[:i]] = kv[i+1:]
		}
	}
	o, err := bashtool.Run(bashtool.Params{
		Args: args, Cfg: a.cfg, OutFile: outfile, Session: a.h, Environ: env,
		OnStart: func(p *bashtool.Proc) bool {
			a.mu.Lock()
			a.proc = p
			c := a.cancelled
			a.mu.Unlock()
			return c
		},
		OnExit: func() {
			a.mu.Lock()
			a.proc = nil
			a.mu.Unlock()
		},
		AfterWait: a.checkCancel,
		PreHook:   a.preBashHook,
		PostHook:  a.postBashHook,
	})
	if err != nil {
		return "", err
	}
	if o.Early {
		return o.Result, nil
	}
	a.addInt("bash_calls", 1)
	a.journal("tool_result", "tool", "bash", "exit_code", int64(o.Exit), "killed", o.Killed, "duration_s", pyRound(o.DurationS, 1),
		"chars", int64(o.Chars), "output", outfile)
	return o.Result, nil
}

// ---- session lock --------------------------------------------------------------------------------------------------- //

// sessionLock is Agent._session_lock: an advisory lock per session directory so two processes (e.g. CLI and Web)
// cannot corrupt one session. The returned function releases it.
func (a *Agent) sessionLock() (func(), error) {
	if err := os.MkdirAll(a.stateDir, 0o777); err != nil {
		return nil, err
	}
	lf, err := os.OpenFile(filepath.Join(a.stateDir, "session.lock"), os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o666)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lf.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, &SessionBusy{fmt.Sprintf("session %s is already running in another Freehand process", pathName(a.h))}
		}
		return nil, err
	}
	return func() {
		syscall.Flock(int(lf.Fd()), syscall.LOCK_UN)
		lf.Close()
	}, nil
}

func (a *Agent) withSessionLock(f func() int) (int, error) {
	unlock, err := a.sessionLock()
	if err != nil {
		return 0, err
	}
	defer unlock()
	return f(), nil
}

// ---- loop ------------------------------------------------------------------------------------------------------------ //

// StatusLine is status_line().
func (a *Agent) StatusLine() string {
	cost := ""
	if get(a.meta, "cost_known") == nil || truthy(get(a.meta, "cost_known")) {
		cost = " | $" + fmtF(a.metaFloat("cost_usd"), 2)
	}
	window := ""
	if w := get(a.cfg, "context_window"); truthy(w) {
		n, err := asInt(w)
		if err != nil {
			panic(err)
		}
		window = " / " + commas(n)
	}
	if a.host != nil && !a.editedPending && a.host.replayHint != "" {
		return fmt.Sprintf("[harness] turn %d | context %s%s | %s%s | %s min elapsed", a.metaInt("turn"), commas(a.metaInt("last_context_tokens")), window, a.host.replayHint, cost, fmtF((now()-a.metaFloat("t0"))/60, 1))
	}
	return fmt.Sprintf("[harness] turn %d | context %s%s tokens | total in %s (cached %s) out %s%s | %s min elapsed",
		a.metaInt("turn"), commas(a.metaInt("last_context_tokens")), window, commas(a.metaInt("input_tokens")),
		commas(a.metaInt("cached_tokens")), commas(a.metaInt("output_tokens")), cost, fmtF((now()-a.metaFloat("t0"))/60, 1))
}

func (a *Agent) finish(status, summary string) {
	a.meta.Set("status", status)
	a.meta.Set("finish_summary", summary)
	if err := os.WriteFile(filepath.Join(a.logDir, "result.md"), []byte("# "+status+"\n\n"+summary+"\n"), 0o666); err != nil {
		panic(err)
	}
	a.journal("finish", "status", status, "summary", textutil.Prefix(summary, 2000))
	a.saveTranscript(true)
	a.saveMeta()
	cost := "cost unknown"
	if get(a.meta, "cost_known") == nil || truthy(get(a.meta, "cost_known")) {
		cost = "$" + fmtF(a.metaFloat("cost_usd"), 2)
	}
	a.log(fmt.Sprintf("finished: %s after %d turns, %s", status, a.metaInt("turn"), cost))
}

// start loads state, config and prompt. Returns whether an earlier run of this session was resumed.
func (a *Agent) start() bool {
	resumed := a.loadState()
	a.stateLoaded = true
	a.loadConfig()
	if a.provider != nil {
		a.provider.Close()
	}
	p, err := GetProvider(get(a.cfg, "provider"))
	if err != nil {
		panic(err)
	}
	a.provider = p
	a.loadPrompt()
	a.meta.Set("src_hash", a.srcHashFn())
	if resumed {
		a.repairToolPairs()
	}
	return resumed
}

// Run is Agent.run(): headless, work on task.md until the model replies without a tool call or a stop condition.
func (a *Agent) Run() (int, error) {
	return a.withSessionLock(func() int {
		resumed := a.start()
		if !resumed {
			task := "No task given."
			if b, err := os.ReadFile(filepath.Join(a.h, "task.md")); err == nil {
				if !utf8Valid(b) {
					panic(&pyx.Error{Type: "UnicodeDecodeError", Msg: "task.md is not valid UTF-8"})
				}
				// Path.read_text() uses universal newlines: \r\n and a lone \r become \n.
				task = strings.ReplaceAll(strings.ReplaceAll(string(b), "\r\n", "\n"), "\r", "\n")
			} else if !os.IsNotExist(err) {
				panic(err)
			}
			a.items = []any{a.provider.User([]any{obj("type", "input_text", "text", task)})}
			a.saveTranscript(true)
			a.log(fmt.Sprintf("start: model=%s effort=%s api=%s", str(get(a.cfg, "model")), str(get(a.cfg, "reasoning_effort")),
				str(get(a.cfg, "api_base"))))
		} else {
			a.log(fmt.Sprintf("resumed at turn %d (%d items)", a.metaInt("turn"), len(a.items)))
		}
		status, summary, err := a.runTurn(false)
		if err != nil {
			panic(err)
		}
		a.finish(status, summary)
		if status == "error" || status == "stopped_usage_limit" {
			return 1
		}
		return 0
	})
}

func (a *Agent) maxCostReached() (bool, string) {
	mc := get(a.cfg, "max_cost_usd")
	if truthy(mc) {
		f, err := asFloat(mc)
		if err != nil {
			panic(err)
		}
		if a.metaFloat("cost_usd") >= f {
			return true, "max_cost_usd=" + str(mc) + " reached"
		}
	}
	return false, ""
}

var (
	reEffort = regexpMust(`(?i)` + bL + `(?:effort|reasoning_effort)` + bR)
	reImage  = regexpMust(`(?i)` + bL + `(?:image|vision|multimodal)` + bR)
	reReason = regexpMust(`(?i)reasoning|encrypted|thinking|signature|thought`)
	reCtx    = regexpMust(`(?i)context (length|window)|maximum context|prompt is too long|input token count.*exceeds|` +
		`exceeded the model's context size`)
)

func (a *Agent) contextFull() (string, string) {
	window := ""
	if w := get(a.cfg, "context_window"); truthy(w) {
		n, err := asInt(w)
		if err != nil {
			panic(err)
		}
		window = " of " + commas(n)
	}
	return "context_full", fmt.Sprintf("the context no longer fits the model's window%s tokens (last request: %s tokens before this turn)",
		window, commas(a.metaInt("last_context_tokens")))
}

// runTurn calls the model and runs its tools until the turn ends. Returns (status, summary); a non-nil error is
// Cancelled (the caller's cancel path) and anything unexpected panics into the crash path.
func (a *Agent) runTurn(interactive bool) (string, string, error) {
	startTurn := a.metaInt("turn")
	emptyReplies := 0
	var prog *progress.Reminder
	if get(a.cfg, "progress_updates") == true {
		prog = progress.NewReminder(nil)
	}
	overflowCompacted := false
	for {
		mt := int64(1_000_000_000)
		if v := get(a.cfg, "max_turns"); truthy(v) {
			n, err := asInt(v)
			if err != nil {
				panic(err)
			}
			mt = n
		}
		if a.metaInt("turn")-startTurn >= mt {
			return "stopped_max_turns", "max_turns=" + str(get(a.cfg, "max_turns")) + " reached", nil
		}
		if hit, msg := a.maxCostReached(); hit {
			return "stopped_max_cost", msg, nil
		}
		if err := a.checkCancel(); err != nil {
			return "", "", err
		}
		a.loadTranscriptIfEdited("before the call")
		a.flushNotes()
		if a.host != nil && a.host.Pending != nil && a.metaInt("turn") > startTurn {
			for _, msg := range a.host.Pending() {
				a.QueueMessage(msg, nil)
			}
		}
		for _, q := range a.takePending(-1) {
			a.items = append(a.items, a.provider.User(append([]any{obj("type", "input_text", "text", q.text)}, q.images...)))
			if a.host != nil {
				if a.host.rollback != nil {
					a.host.rollback = append(a.host.rollback, a.items[len(a.items)-1])
				}
				a.host.archiveInput(a.items[len(a.items)-1])
			}
			a.journal("user", "text", q.text, "queued", true, "images", int64(len(q.images)))
			a.observe("delivered", "text", q.text, "images", q.imagesList())
		}
		a.addInt("turn", 1)
		if !overflowCompacted {
			if _, err := a.compactContext(false); err != nil {
				return "", "", err
			}
		}
		if hit, msg := a.maxCostReached(); hit {
			return "stopped_max_cost", msg, nil
		}
		if prog != nil {
			if note, ok := prog.Note(); ok {
				a.appendNote(note)
				a.journal("progress_reminder", "count", int64(prog.Sent))
				a.saveTranscript(true)
			}
		}
		a.observe("model_call", "turn", a.metaInt("turn"))
		var checkpoint *jsonx.Object
		if s, err := compaction.SettingsFor(a.cfg); err != nil {
			panic(&pyx.Error{Type: "ValueError", Msg: err.Error()})
		} else if s.Enabled {
			checkpoint = compaction.UsageCheckpoint(a.compactionContext())
		}
		resp, err := a.callModel()
		if h := a.host; h != nil && h.interrupted {
			h.interrupted = false
			if h.ctx.Err() != nil {
				return "", "", h.ctx.Err()
			}
			// Discard the superseded answer (including any proposed tool calls).
			// The next loop drains Pending into the same transcript, with all
			// completed tool results intact. Never replay a turn or its tools.
			h.account(resp)
			continue
		}
		if err != nil {
			var me *ModelError
			var nl *auth.NeedLogin
			var cn *Cancelled
			switch {
			case errors.As(err, &cn):
				return "", "", err
			case errors.As(err, &nl):
				return "error", nl.Error(), nil
			case !errors.As(err, &me):
				panic(err)
			}
			// Do not retry a rejected account or model as a transcript error.
			if a.host != nil && (me.Code == "model_not_found" || me.needsLogin()) {
				return "", "", a.host.providerError(me)
			}
			exc := me
			// An effort validation error cannot be repaired by rewriting the conversation or dropping thinking.
			if exc.Status == 400 && reEffort.MatchString(exc.Body) {
				return "error", a.FailureText(exc), nil
			}
			if overflow(exc.Status, exc.Code, exc.Body) {
				if !overflowCompacted {
					ok, cerr := a.compactContext(true)
					if cerr != nil {
						return "", "", cerr
					}
					if ok {
						overflowCompacted = true
						continue
					}
				}
				s, t := a.contextFull()
				return s, t, nil
			}
			lastGood := filepath.Join(a.stateDir, "transcript.last_good.json")
			if st, serr := os.Stat(lastGood); a.editedPending && exc.RejectsTranscriptEdit() && serr == nil && st.Mode().IsRegular() {
				raw, rerr := os.ReadFile(lastGood)
				if rerr != nil {
					panic(rerr)
				}
				data, jerr := jsonx.UnmarshalBytes(raw)
				if jerr != nil {
					panic(jerr)
				}
				l, msg := itemsOfStrict(data)
				if msg != "" {
					panic(&pyx.Error{Type: "KeyError", Msg: msg})
				}
				a.items = l
				if h := a.host; h != nil && h.rollback != nil {
					// Restore the prefix *and* completed side effects/steering.
					a.items = h.rollback
					h.rollback = nil
					h.log.Revisions = h.log.Revisions[:h.rollbackRev]
				}
				reason := "stream validation"
				if exc.Status == 400 || exc.Status == 422 {
					reason = fmt.Sprintf("HTTP %d", exc.Status)
				}
				a.appendNote(fmt.Sprintf("[harness] the API rejected your edited transcript (%s); "+
					"the last accepted transcript was restored. Error: %s", reason, textutil.Prefix(exc.Body, 1500)))
				a.journal("transcript_revert", "error", textutil.Prefix(exc.Body, 1500))
				a.editedPending = false
				a.saveTranscript(true)
				a.saveMeta()
				continue
			}
			if exc.Status == 400 && unpairedRe.MatchString(exc.Body) && a.repairToolPairs() > 0 {
				continue
			}
			imageRejected := ((exc.Status == 400 || exc.Status == 422) && (reImage.MatchString(exc.Body) || ImageInputError(exc.Body))) ||
				(exc.Status == 200 && ImageInputError(exc.Body))
			if imageRejected && a.provider.StripImages(a.items) > 0 {
				// A rejected image part poisons every later request, including crash resumes: drop the attachments.
				if exc.Status == 400 || exc.Status == 422 {
					a.appendNote(fmt.Sprintf("[harness] the API rejected an attached image (HTTP %d), "+
						"so every image attached so far was removed from your transcript. "+
						"Inspect such files with bash before viewing them. Error: ", exc.Status) + textutil.Prefix(exc.Body, 1000))
				}
				a.journal("image_strip", "error", textutil.Prefix(exc.Body, 1000))
				a.saveTranscript(true)
				a.saveMeta()
				continue
			}
			if exc.Status == 400 && reReason.MatchString(exc.Body) && a.provider.StripReasoning(&a.items) > 0 {
				// Encrypted reasoning only verifies for the model that produced it.
				a.appendNote("[harness] the API rejected earlier reasoning items (HTTP 400), so " +
					"they were removed from your transcript. Error: " + textutil.Prefix(exc.Body, 1000))
				a.journal("reasoning_strip", "error", textutil.Prefix(exc.Body, 1000))
				a.saveTranscript(true)
				a.saveMeta()
				continue
			}
			if exc.Code == UsageLimitCode {
				return "stopped_usage_limit", "Usage limit reached on your ChatGPT plan (or on Freehand's share " +
					"of it). Manage usage: " + auth.UsageURL, nil
			}
			if exc.Code == "context_length_exceeded" || reCtx.MatchString(exc.Body) {
				s, t := a.contextFull()
				return s, t, nil
			}
			if a.host != nil {
				return "", "", a.host.providerError(exc)
			}
			return "error", a.FailureText(exc), nil
		}
		a.editedPending = false // the API accepted what we sent
		if a.host != nil {
			a.host.rollback = nil
		}
		if st, ok := get(resp, "_steered").([]any); ok && len(st) > 0 {
			a.steered(st) // steering enters the loop here: the transport reports what the running response took in
		}
		a.account(resp)
		if a.host != nil {
			a.host.account(resp)
		}
		overflowCompacted = false
		if checkpoint != nil {
			cp := copyObj(checkpoint)
			cp.Set("tokens", a.metaInt("last_context_tokens"))
			a.meta.Set("compaction_usage", cp)
		}
		if refused, ok := a.handleRefusal(resp); ok {
			a.saveTranscript(true)
			a.saveMeta()
			return "stopped_refusal", refused, nil
		}
		newItems, calls, reply := a.provider.Digest(resp, keepReasoning(a.cfg))
		if a.host != nil {
			if err := a.host.checkCalls(calls, resp); err != nil {
				return "", "", err
			}
			a.host.progress = reply
		}
		if len(calls) == 0 && pyx.Strip(reply) == "" && get(resp, "status") != "incomplete" {
			// A completed API request can still contain no answer. Retry without adding empty assistant turns.
			emptyReplies++
			for _, it := range newItems {
				if o, ok := it.(*jsonx.Object); ok && get(o, "role") == "user" {
					a.items = append(a.items, it)
				}
			}
			a.saveTranscript(true)
			a.saveMeta()
			if emptyReplies >= 3 {
				return "error", "the model returned no assistant text or tool calls in 3 consecutive responses; " +
					"no final answer was received", nil
			}
			a.log(fmt.Sprintf("model returned no assistant text or tool calls; retrying in %ss (%d/2)", fmtG(RetryDelayS), emptyReplies))
			a.observe("retry", "reason", "the model sent an empty reply", "status", nil, "wait_s", RetryDelayS,
				"attempt", int64(emptyReplies), "max_retries", int64(2), "layer", "empty")
			if err := a.sleep(RetryDelayS); err != nil {
				return "", "", err
			}
			continue
		}
		emptyReplies = 0
		if prog != nil {
			prog.Observe(reply)
		}
		a.items = append(a.items, newItems...)
		if a.host != nil {
			a.host.archiveEnd = len(a.host.archive)
			a.host.archive = append(a.host.archive, newItems...)
			a.host.batchStart = len(a.items) - len(newItems)
			a.host.projection = nil
			a.host.edited = false
		}
		if get(resp, "status") == "incomplete" {
			a.notes = append(a.notes, "[harness] the model response was cut off: "+dumpsASCII(get(resp, "incomplete_details")))
		}
		if reply != "" {
			a.journal("assistant", "text", reply)
		}
		if it := get(resp, "input_transformations"); truthy(it) {
			a.journal("input_transformations", "entries", it)
		}
		for k, call := range calls {
			k++
			if err := a.checkCancel(); err != nil {
				return "", "", err
			}
			name := call.Name
			var args any
			var result string
			haveResult := false
			argText := "{}"
			if truthy(call.Arguments) {
				s, ok := call.Arguments.(string)
				if !ok {
					panic(&pyx.Error{Type: "TypeError", Msg: "the JSON object must be str, bytes or bytearray, not " + typeName(call.Arguments)})
				}
				argText = s
			}
			if v, jerr := jsonx.Unmarshal(argText); jerr != nil {
				args, result, haveResult = jsonx.NewObject(), fmt.Sprintf("%s: arguments are not valid JSON (%s)", pyName(name), pyJSONError(jerr, argText)), true
			} else {
				args = v
				if truthy(call.Invalid) {
					result, haveResult = str(call.Invalid), true
				} else if msg := InvalidArguments(name, args); msg != "" {
					result, haveResult = msg, true
				}
			}
			a.addInt("tool_calls", 1)
			a.journal("tool_call", "tool", name, "args", dumpsU(args))
			var startOut any
			if name == "bash" && !haveResult && a.host == nil {
				startOut = a.outPath(k)
			}
			a.observe("tool_start", "name", name, "args", args, "output", startOut)
			if !haveResult {
				var terr error
				func() {
					defer func() {
						if r := recover(); r != nil {
							if e, ok := r.(error); ok {
								terr = e
								return
							}
							panic(r)
						}
					}()
					if a.host != nil {
						// checkCalls validated the complete batch before dispatch.
						result, terr = a.host.execute(a, call, args.(*jsonx.Object))
					} else if name == "bash" {
						result, terr = a.toolBash(args.(*jsonx.Object), k)
					} else {
						result = "unknown tool " + pyName(name)
					}
				}()
				if terr != nil {
					var cn *Cancelled
					if errors.As(terr, &cn) {
						return "", "", terr
					}
					result = fmt.Sprintf("%s: the tool call failed (%s: %s)", pyName(name), pyClassName(terr), pyErrText(terr))
					a.journal("tool_error", "tool", name, "error", textutil.Prefix(result, 3000))
				}
			}
			a.items = append(a.items, a.provider.ToolResult(call.ID, result))
			if a.host != nil {
				a.host.archive = append(a.host.archive, a.items[len(a.items)-1])
			}
			a.observe("tool_end", "name", name, "args", args, "result", result)
		}
		if h := a.host; h != nil && h.edited {
			// Include steering delivered before this response, even if unsaved.
			a.savedLen = h.batchStart
			before := a.items
			a.loadTranscriptIfEdited("mid-turn")
			if a.editedPending {
				a.reqEnds = nil // previous cache breakpoints refer to the unedited order
				h.recordEdit("edit", before[:h.batchStart], h.projection, before)
				h.log.rebind(h.projection, a.items)
				if h.History != nil {
					a.notes = append(a.notes, h.historyNotice())
				}
			}
		} else {
			a.loadTranscriptIfEdited("mid-turn")
		}
		a.flushNotes() // so transcript.json is exactly what the next call sends
		if v, has := a.cfg.Get("status_line"); !has || truthy(v) {
			a.appendNote(a.StatusLine())
			if a.host != nil {
				a.host.archive = append(a.host.archive, a.items[len(a.items)-1])
			}
		}
		a.saveTranscript(true)
		a.saveMeta()
		a.log(textutil.Suffix(a.StatusLine(), textutil.Len(a.StatusLine())-10) + fmt.Sprintf(" | %d tool calls | %d items", len(calls), len(a.items)))
		// A reply cut off by the output limit is not the model's decision to stop: it gets another call.
		if len(calls) == 0 && get(resp, "status") != "incomplete" {
			if interactive {
				return "replied", reply, nil
			}
			return "done", reply, nil
		}
	}
}

func keepReasoning(cfg *jsonx.Object) bool {
	v, has := cfg.Get("keep_reasoning_items")
	return !has || truthy(v)
}

func pyName(v any) string {
	if v == nil {
		return "None"
	}
	return str(v)
}

func itemsOfStrict(data any) ([]any, string) {
	d, ok := data.(*jsonx.Object)
	if !ok {
		return nil, "list indices must be integers or slices, not str"
	}
	v, has := d.Get("items")
	if !has {
		return nil, "'items'"
	}
	l, _ := v.([]any)
	return l, ""
}

func (a *Agent) unboundedConn() bool {
	v, has := a.cfg.Get("unbounded_connection_retries")
	return !has || truthy(v)
}
