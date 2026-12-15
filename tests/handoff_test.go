package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"manager/internal/testenv"
	"manager/runtime"
)

// Verifies: S1.21.1, S1.21.2, S1.21.3, S1.21.4, S1.7.1, F1.21, F2.15, S1.9.2, S1.19.2.
// Two distinct instances exercise the real CLI, provider adapter, MCP server
// and private shells. No real Docker or provider account is used. The
// application names its project and reaches the handoff through run and api,
// once through Docker Agent and once through a claude account's Claude CLI.
func TestReviewHandoff(t *testing.T) {
	testenv.NeedSandbox(t)
	for _, account := range []string{"docker-agent", "claude"} {
		t.Run(account, func(t *testing.T) { reviewHandoff(t, account) })
	}
}

func reviewHandoff(t *testing.T, account string) {
	if goruntime.GOOS != "darwin" {
		t.Skip("macOS development sandbox")
	}
	s := newSandbox(t)
	parent, err := filepath.EvalSymlinks(filepath.Dir(s.home))
	if err != nil {
		t.Fatal(err)
	}
	s.home = filepath.Join(parent, "state")
	s.project = "cortexos"
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gitIn := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("/usr/bin/git", args...)
		cmd.Dir = dir
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + root, "GIT_CONFIG_NOSYSTEM=1"}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(string(out), err)
		}
		return string(out)
	}
	git := func(args ...string) {
		t.Helper()
		gitIn(root, args...)
	}
	git("init", "-b", "feature/example")
	commit := func() {
		git("-c", "user.name=Tester", "-c", "user.email=t@localhost", "commit", "--allow-empty", "-m", "example")
	}
	commit()
	provider, login := filepath.Join(root, "fixture"), realDir(t)
	if out, err := exec.Command("go", "build", "-o", provider, "./testdata/permission").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	sock := s.exe + ".sock"
	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	s.dir = filepath.Join(root, "team")
	if err := os.CopyFS(s.dir, os.DirFS("../examples/shell")); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(s.dir, "compose.yaml")
	team, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	write(t, file, string(team)+"    instances: true\n")
	model, agentfile := "openai/gpt-5", filepath.Join(s.dir, "Agentfile")
	if account == "claude" {
		testenv.NeedUserName(t)
		model = "anthropic/claude-sonnet-4-5"
		write(t, agentfile, "version: 1\ndriver: docker-agent\nmodel: "+model+"\ntimeout_seconds: 90\npermissions: [mcp.call]\nmcp: {manager: [shell]}\n")
	}
	s.run("compose", "apply")
	path := s.run("connection", "path")
	write(t, path, fmt.Sprintf(`version: 3
accounts:
  main:
    provider: %s
    driver: %s
    executable: %q
    config_dir: %q
connections:
  builder:
    actor: builder
    identity: team
    role: builder
    accounts: [main]
    networks: [local]
    mcp: {manager: [shell]}
    shell: {persist: true, executable: /usr/bin/false, socket: %q, image: "sha256:%s"}
    terminals: {scratch: {workspace_id: %q}}
    development:
      app: {root: %q, branch: feature/example}
      other: {root: %q, branch: feature/example}
`, providerOf(model), account, provider, login, sock, strings.Repeat("a", 64), strings.Repeat("c", 64), root, root))
	// The Claude CLI's session is new on each run.
	backend := func(id string) bool { return id == backendID || account == "claude" && len(id) == 36 }
	for _, check := range [][]string{{"--json"}, {"--check", "--json"}} {
		var report struct {
			Project     string
			Actor       struct{ Role string }
			Activity    struct{ Role string }
			Accounts    []struct{ Name, Provider string }
			Terminals   map[string]struct{ Live, Network bool }
			Workspace   string   `json:"shell_workspace"`
			Development []string `json:"development_projects"`
			Handoff     bool     `json:"supports_review_handoff"`
			Handover    bool     `json:"supports_candidate_handover"`
			Capture     bool     `json:"supports_session_capture"`
			Read        bool     `json:"supports_read_folders"`
		}
		raw := s.run(append([]string{"inspect", "builder"}, check...)...)
		if json.Unmarshal([]byte(raw), &report) != nil || report.Project != "cortexos" || report.Actor.Role != "builder" || report.Activity.Role != "builder" ||
			len(report.Accounts) != 1 || report.Accounts[0].Name != "main" || report.Accounts[0].Provider != providerOf(model) || len(report.Terminals) != 1 || report.Terminals["scratch"].Live ||
			report.Workspace != "persistent" || strings.Join(report.Development, ",") != "app,other" || !report.Handoff || !report.Handover || !report.Capture || !report.Read ||
			strings.Contains(raw, root) {
			t.Fatal(raw)
		}
	}
	// A terminal admits only its own instance, before any engine starts, even
	// to check its version or login.
	started := func() string {
		data, _ := os.ReadFile(filepath.Join(login, "started"))
		return string(data)
	}
	before := started()
	elsewhere := fmt.Sprintf(`{"version":1,"request_id":"elsewhere","project":"scratch","workspace_id":%q,"input":{"prompt":"run scratch check"}}`, strings.Repeat("d", 64))
	if got := s.task("builder", elsewhere, false); got.Error != "terminal_unavailable" || got.ProcessID != "" || started() != before {
		t.Fatal(got, started())
	}
	red, blue := strings.Repeat("a", 64), strings.Repeat("b", 64)
	capture := fmt.Sprintf(`{"version":1,"request_id":"build","project":"app","workspace_id":%q,"capture_changes":true,"input":{"prompt":"handoff fixture"}}`, red)
	first := s.task("builder", capture, true)
	if len(first.ChangeID) != 64 || !backend(first.BackendID) || first.Account != "main" || first.Model != model {
		t.Fatalf("capture: %+v", first)
	}
	// Only red's development copy exists yet.
	locks, err := filepath.Glob(filepath.Join(filepath.Dir(path), "workspaces", "*.lock"))
	if err != nil || len(locks) != 1 {
		t.Fatal(locks, err)
	}
	commit() // The upstream branch can move without changing the review.
	check := fmt.Sprintf(`{"version":1,"request_id":"review","project":"app","workspace_id":%q,"review":{"process_id":%q,"workspace_id":%q,"change_id":%q},"input":{"prompt":"git diff --cached handoff fixture"}}`, blue, first.ProcessID, red, first.ChangeID)
	if got := s.task("builder", check, true); got.ChangeID != first.ChangeID || string(got.Result) != `"isolated"` {
		t.Fatal(got)
	}
	verify := strings.Replace(check, `"review","project"`, `"checked","verify_changes":true,"project"`, 1)
	got := s.task("builder", verify, true)
	if len(got.Candidate) != 40 || got.Checks != "passed" || got.ChangeID != first.ChangeID {
		t.Fatal(got)
	}
	// The application takes the recorded candidate as a new private file and
	// fetches it into a repository of its own. The base commit's subject,
	// "example", never reaches the answer.
	out := realDir(t)
	bundle := filepath.Join(out, "candidate.bundle")
	raw := s.run("candidate", got.Candidate, bundle)
	var handed runtime.CandidateResponse
	if json.Unmarshal([]byte(raw), &handed) != nil || handed.Status != "succeeded" || handed.Candidate != got.Candidate ||
		len(handed.Base) != 40 || handed.Bytes < 1 || handed.Error != "" || strings.Contains(raw, "example") {
		t.Fatal(raw)
	}
	if info, err := os.Lstat(bundle); err != nil || info.Mode() != 0600 || info.Size() != handed.Bytes {
		t.Fatal(info, err)
	}
	scratch := realDir(t)
	gitIn(scratch, "init", "-q", "-b", "scratch")
	gitIn(scratch, "fetch", "-q", root, "feature/example")
	gitIn(scratch, "bundle", "verify", bundle)
	gitIn(scratch, "fetch", "-q", bundle, "refs/heads/candidate")
	gitIn(scratch, "cat-file", "-e", got.Candidate+":untracked")
	if parent := gitIn(scratch, "rev-parse", got.Candidate+"^"); parent != handed.Base+"\n" {
		t.Fatal(parent, handed.Base)
	}
	git("diff", "--exit-code", "HEAD")
	// A refusal is one JSON object too, and writes nothing.
	refused := func(args ...string) string {
		t.Helper()
		data, err := s.command(t.Context(), append([]string{"candidate"}, args...)...).Output()
		var res runtime.CandidateResponse
		if err == nil || json.Unmarshal(data, &res) != nil || res.Status != "refused" || res.Candidate != "" || res.Base != "" || res.Bytes != 0 {
			t.Fatal(string(data), err)
		}
		return res.Error
	}
	link, via := filepath.Join(out, "link.bundle"), filepath.Join(realDir(t), "via")
	if err := os.Symlink(filepath.Join(out, "target.bundle"), link); err != nil || os.Symlink(out, via) != nil {
		t.Fatal(err)
	}
	for file, want := range map[string]string{
		bundle: "file_exists", link: "file_exists",
		filepath.Join(s.home, "candidate.bundle"): "file_in_manager_home",
		filepath.Join(via, "new.bundle"):          "file_invalid",
		"new.bundle":                              "file_invalid",
	} {
		if code := refused(got.Candidate, file); code != want {
			t.Fatal(file, code)
		}
	}
	unknown := filepath.Join(out, "unknown.bundle")
	for _, id := range []string{strings.Repeat("e", 40), "../" + got.Candidate[3:], first.ChangeID} {
		if code := refused(id, unknown); code != "candidate_unavailable" {
			t.Fatal(id, code)
		}
	}
	if code := refused(got.Candidate); code != "invalid_request" {
		t.Fatal(code)
	}
	if files, err := os.ReadDir(out); err != nil || len(files) != 2 {
		t.Fatal("refusals wrote files", files, err)
	}
	// And through the MCP control API, with lifecycle progress.
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	progress := make(chan string, 16)
	client := mcp.NewClient(&mcp.Implementation{Name: "application", Version: "1"}, &mcp.ClientOptions{
		ProgressNotificationHandler: func(_ context.Context, req *mcp.ProgressNotificationClientRequest) {
			select {
			case progress <- req.Params.Message:
			default: // A burst must never stall the client.
			}
		},
	})
	api, err := client.Connect(ctx, &mcp.CommandTransport{Command: s.command(ctx, "api", "builder"), TerminateDuration: time.Second}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer api.Close()
	submit := func(body, token string) (reply runtime.TaskResponse) {
		t.Helper()
		params := &mcp.CallToolParams{Name: "run", Arguments: json.RawMessage(body)}
		if token != "" {
			params.SetProgressToken(token)
		}
		res, err := api.CallTool(ctx, params)
		if err != nil || res.IsError {
			t.Fatal(res, err)
		}
		data, _ := json.Marshal(res.StructuredContent)
		if err := json.Unmarshal(data, &reply); err != nil {
			t.Fatal(err)
		}
		return reply
	}
	reply := submit(strings.Replace(verify, `"checked"`, `"api-checked"`, 1), "application")
	type lifecycle struct {
		Actor, Process, Event string
		RequestID             string `json:"request_id"`
		InstanceID            string `json:"instance_id"`
	}
	var start lifecycle
	for start.Event != "start" { // Notifications may be handled out of order.
		select {
		case message := <-progress:
			start = lifecycle{}
			if err := json.Unmarshal([]byte(message), &start); err != nil {
				t.Fatal(message, err)
			}
		case <-ctx.Done():
			t.Fatal("no start progress", reply)
		}
	}
	if start.Actor != "builder" ||
		start.Process != reply.ProcessID || start.RequestID != "api-checked" || start.InstanceID == "" || start.InstanceID != reply.InstanceID ||
		reply.Status != "succeeded" || string(reply.Result) != `"isolated"` || reply.Error != "" || reply.ChangeID != first.ChangeID ||
		len(reply.Candidate) != 40 || reply.Checks != "passed" || !backend(reply.BackendID) || reply.Account != "main" || reply.Model != model {
		t.Fatal(start, reply)
	}
	bad := strings.Replace(capture, `"build"`, `"invalid","verify_changes":true`, 1)
	if result := s.task("builder", bad, false); result.ProcessID != "" || result.Candidate != "" {
		t.Fatal(result)
	}
	// checks belongs only to a request that asks for a candidate, and none
	// is its one word.
	for i, body := range []string{
		strings.Replace(capture, `"build"`, `"checks-capture","checks":"none"`, 1),
		strings.Replace(check, `"review","project"`, `"checks-review","checks":"none","project"`, 1),
		strings.Replace(verify, `"checked"`, `"checks-all","checks":"all"`, 1),
	} {
		if got := s.task("builder", body, false); got.Error != "invalid_request" || got.ProcessID != "" {
			t.Fatal(i, got)
		}
	}
	// A change the fixed checks refuse gets no candidate by default. Asked
	// for no checks, the review records the candidate with checks not_run,
	// which history and trace show too, and it is handed over as any other.
	green := strings.Repeat("f", 64)
	broken := s.task("builder", strings.NewReplacer(`"build"`, `"broken"`, red, green, "handoff fixture", "broken handoff fixture").Replace(capture), true)
	if len(broken.ChangeID) != 64 {
		t.Fatal(broken)
	}
	refuse := strings.NewReplacer(`"checked"`, `"broken-checked"`, first.ProcessID, broken.ProcessID, red, green, first.ChangeID, broken.ChangeID).Replace(verify)
	if got := s.task("builder", refuse, true); got.Candidate != "" || got.Checks != "checks_failed" || got.ChangeID != broken.ChangeID {
		t.Fatal(got)
	}
	unchecked := s.task("builder", strings.Replace(refuse, `"broken-checked"`, `"unchecked","checks":"none"`, 1), true)
	if len(unchecked.Candidate) != 40 || unchecked.Checks != "not_run" || unchecked.ChangeID != broken.ChangeID || string(unchecked.Result) != `"isolated"` {
		t.Fatal(unchecked)
	}
	// A path the fixed checks cannot check answers unsupported_path and no
	// candidate by default. Asked for no checks, it gets one with not_run.
	other := strings.Repeat("9", 64)
	odd := s.task("builder", strings.NewReplacer(`"build"`, `"odd"`, red, other, "handoff fixture", "unsupported handoff fixture").Replace(capture), true)
	if len(odd.ChangeID) != 64 {
		t.Fatal(odd)
	}
	oddCheck := strings.NewReplacer(`"checked"`, `"odd-checked"`, first.ProcessID, odd.ProcessID, red, other, first.ChangeID, odd.ChangeID).Replace(verify)
	if got := s.task("builder", oddCheck, true); got.Candidate != "" || got.Checks != "unsupported_path" || got.ChangeID != odd.ChangeID {
		t.Fatal(got)
	}
	oddNone := strings.Replace(oddCheck, `"odd-checked"`, `"odd-unchecked","checks":"none"`, 1)
	if got := s.task("builder", oddNone, true); len(got.Candidate) != 40 || got.Checks != "not_run" || got.ChangeID != odd.ChangeID {
		t.Fatal(got)
	}
	// Git's whitespace check is one of the fixed checks. Trailing whitespace
	// answers diff_or_bundle_failed and no candidate by default. Asked for no
	// checks, the change gets its candidate with not_run, whitespace and all.
	loose := strings.Repeat("8", 64)
	spaced := s.task("builder", strings.NewReplacer(`"build"`, `"spaced"`, red, loose, "handoff fixture", "spaced handoff fixture").Replace(capture), true)
	if len(spaced.ChangeID) != 64 {
		t.Fatal(spaced)
	}
	spacedCheck := strings.NewReplacer(`"checked"`, `"spaced-checked"`, first.ProcessID, spaced.ProcessID, red, loose,
		first.ChangeID, spaced.ChangeID, "handoff fixture", "spaced handoff fixture").Replace(verify)
	if got := s.task("builder", spacedCheck, true); got.Candidate != "" || got.Checks != "diff_or_bundle_failed" || got.ChangeID != spaced.ChangeID {
		t.Fatal(got)
	}
	spacedNone := s.task("builder", strings.Replace(spacedCheck, `"spaced-checked"`, `"spaced-unchecked","checks":"none"`, 1), true)
	if len(spacedNone.Candidate) != 40 || spacedNone.Checks != "not_run" || spacedNone.ChangeID != spaced.ChangeID {
		t.Fatal(spacedNone)
	}
	taken := filepath.Join(realDir(t), "spaced.bundle")
	if raw := s.run("candidate", spacedNone.Candidate, taken); !strings.Contains(raw, `"status":"succeeded"`) {
		t.Fatal(raw)
	}
	gitIn(scratch, "fetch", "-q", taken, "refs/heads/candidate")
	if kept := gitIn(scratch, "show", spacedNone.Candidate+":spaced.txt"); kept != "spaced \n" {
		t.Fatalf("candidate lost the whitespace: %q", kept)
	}
	type entry struct {
		RequestID string `json:"request_id"`
		Handoff   struct{ Candidate, Checks string }
	}
	var history []entry
	if err := json.Unmarshal([]byte(s.run("history", "builder")), &history); err != nil {
		t.Fatal(err)
	}
	if i := slices.IndexFunc(history, func(p entry) bool { return p.RequestID == "unchecked" }); i < 0 || history[i].Handoff.Candidate != unchecked.Candidate {
		t.Fatal("history", history)
	}
	// History and trace show the word each review that asked for a
	// candidate answered, with Manager's fixed checks or without.
	for request, word := range map[string]string{
		"checked": "passed", "broken-checked": "checks_failed", "unchecked": "not_run", "odd-checked": "unsupported_path", "odd-unchecked": "not_run",
		"spaced-checked": "diff_or_bundle_failed", "spaced-unchecked": "not_run",
	} {
		if i := slices.IndexFunc(history, func(p entry) bool { return p.RequestID == request }); i < 0 || history[i].Handoff.Checks != word {
			t.Fatal("history", request, history)
		}
		var traced struct{ Root struct{ Checks string } }
		if err := json.Unmarshal([]byte(s.run("trace", request, "--json")), &traced); err != nil || traced.Root.Checks != word ||
			!strings.Contains(s.run("trace", request), " checks="+word) {
			t.Fatal("trace", request, traced, err)
		}
	}
	if raw := s.run("candidate", unchecked.Candidate, filepath.Join(realDir(t), "unchecked.bundle")); !strings.Contains(raw, `"status":"succeeded"`) {
		t.Fatal(raw)
	}
	if got := s.task("builder", strings.ReplaceAll(strings.Replace(check, `"review","project"`, `"skipped","project"`, 1), "git diff --cached", "skip"), false); got.Error != "review_incomplete" {
		t.Fatal(got)
	}
	// A checked review that then fails clears its candidate. The bundle it
	// stored stays on disk and is never handed over. It starts in a new
	// second, so its commit differs from the recorded ones.
	stored := func() []string {
		files, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "workspaces", "*.bundle"))
		return files
	}
	earlier := stored()
	time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(time.Second)))
	cleared := strings.ReplaceAll(strings.Replace(verify, `"checked"`, `"cleared"`, 1), "git diff --cached", "skip")
	if got := s.task("builder", cleared, false); got.Error != "review_incomplete" || got.Candidate != "" || got.Checks != "" {
		t.Fatal(got)
	}
	var left []string
	for _, file := range stored() {
		if !slices.Contains(earlier, file) {
			left = append(left, strings.TrimSuffix(filepath.Base(file), ".bundle"))
		}
	}
	if len(left) != 1 {
		t.Fatal("no cleared bundle on disk", earlier, left)
	}
	if code := refused(left[0], filepath.Join(out, "cleared.bundle")); code != "candidate_unavailable" {
		t.Fatal(code)
	}
	for i, bad := range []string{
		strings.Replace(check, red, blue, 1), strings.Replace(check, blue, red, 1),
		strings.Replace(check, first.ChangeID, red, 1), strings.Replace(check, `"app"`, `"other"`, 1),
	} {
		// Another workspace, instance, change or project answers as an
		// unknown change, so no refusal tells which exists.
		got := s.task("builder", strings.Replace(bad, `"review","project"`, fmt.Sprintf(`"bad-%d","project"`, i), 1), false)
		if got.Error != "handoff_unavailable" || got.ProcessID != "" || got.Cause == nil || got.Cause.Reason != "unknown_change" {
			t.Fatal(i, got, got.Cause)
		}
	}
	// An unknown previous change is refused before admission. The refusal is
	// no turn of the instance, so the source change stays reviewable.
	processes := len(s.registry().Processes)
	wrong := strings.Replace(capture, `"build"`, `"mismatch","previous_change":"`+red+`"`, 1)
	if result := s.task("builder", wrong, false); result.Error != "handoff_unavailable" || result.Status != "refused" || result.ProcessID != "" ||
		result.Cause == nil || result.Cause.Reason != "stale" {
		t.Error("run admitted a wrong previous change", result, result.Cause)
	}
	if got := submit(strings.Replace(wrong, "mismatch", "api-mismatch", 1), ""); got.Error != "handoff_unavailable" || got.Status != "refused" || got.ProcessID != "" {
		t.Error("api admitted a wrong previous change", got)
	}
	if n := len(s.registry().Processes); n != processes {
		t.Error("refused captures reserved", n-processes, "Processes")
	}
	if got := s.task("builder", strings.Replace(check, `"review","project"`, `"reviewable","project"`, 1), true); got.ChangeID != first.ChangeID {
		t.Fatal(got)
	}
	later := strings.Replace(capture, `"build"`, `"later","previous_change":"`+first.ChangeID+`"`, 1)
	s.task("builder", strings.Replace(later, "handoff fixture", "skip handoff fixture", 1), true)
	if got := s.task("builder", strings.Replace(check, `"review","project"`, `"stale","project"`, 1), false); got.Error != "handoff_unavailable" ||
		got.Cause == nil || got.Cause.Reason != "unknown_change" {
		t.Fatal(got, got.Cause)
	}
	// A session turn captures like a one-shot task, and a one-shot review
	// takes its change. A session turn that asks for a review or checks,
	// with or without capture, is refused before admission, so it is no
	// turn of either instance.
	// The application merges the checked candidate as a merge commit. Red's
	// copy holds exactly that candidate, so its next task starts on the
	// merge, keeps its notes and record, and its change holds only new work.
	git("fetch", "-q", bundle, "refs/heads/candidate")
	git("-c", "user.name=Tester", "-c", "user.email=t@localhost", "merge", "-q", "--no-ff", "-m", "merge", got.Candidate)
	merge := strings.TrimSpace(gitIn(root, "rev-parse", "HEAD"))
	store := strings.TrimSuffix(locks[0], ".lock")
	chat := strings.Replace(capture, `"build"`, `"chat-build"`, 1)
	turn := s.converse("builder", strings.Replace(chat, "handoff fixture", "second handoff fixture", 1))[0]
	if turn.Status != "succeeded" || len(turn.ChangeID) != 64 || turn.ChangeID == first.ChangeID {
		t.Fatal(turn)
	}
	if fetched, err := os.ReadFile(filepath.Join(store+".dev", "repo", ".git", "FETCH_HEAD")); err != nil || !strings.HasPrefix(string(fetched), merge+"\t") {
		t.Fatal("the copy did not move", string(fetched), err)
	}
	if notes, err := os.ReadFile(filepath.Join(store+".dev", "home", "MEMORY.md")); err != nil || string(notes) != "private\n" {
		t.Fatal("lost the notes", string(notes), err)
	}
	if records, err := filepath.Glob(filepath.Join(store+".record", "*-"+first.ProcessID+".txt")); err != nil || len(records) != 1 {
		t.Fatal("lost the record", records, err)
	}
	if status := gitIn(filepath.Join(store+".dev", "repo"), "status", "--porcelain", "--untracked-files=all"); status != "?? second\n" {
		t.Fatal("the change holds more than new work", status)
	}
	chatReview := strings.NewReplacer(first.ProcessID, turn.ProcessID, first.ChangeID, turn.ChangeID, `"review","project"`, `"chat-review","project"`).Replace(check)
	verifyOnly := fmt.Sprintf(`{"version":1,"request_id":"chat-verify","verify_changes":true,"project":"app","workspace_id":%q,"input":{"prompt":"git diff --cached handoff fixture"}}`, blue)
	reviewCapture := strings.Replace(chatReview, `"chat-review"`, `"chat-review-capture","capture_changes":true`, 1)
	for _, got := range s.converse("builder", verifyOnly, reviewCapture, chatReview) {
		if got.Error != "handoff_unavailable" || got.ProcessID != "" || got.Cause == nil || got.Cause.Reason != "request" {
			t.Fatal(got, got.Cause)
		}
	}
	if got := s.task("builder", chatReview, true); got.ChangeID != turn.ChangeID || string(got.Result) != `"isolated"` {
		t.Fatal(got)
	}
	// A copy still held when a turn ends, as by a tool server that outlives
	// its run, gives no change.
	release := filepath.Join(realDir(t), "release")
	t.Cleanup(func() { _ = os.WriteFile(release, nil, 0600) })
	held := strings.NewReplacer("chat-build", "chat-held", "handoff fixture", "second handoff fixture, hold copy "+locks[0]+" until "+release+" now").Replace(chat)
	if got := s.converse("builder", held)[0]; got.Status != "succeeded" || got.ChangeID != "unavailable" {
		t.Fatal(got)
	}
	write(t, release, "")
	lock, err := os.OpenFile(locks[0], os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil; {
		if time.Now().After(deadline) {
			t.Fatal("copy still held")
		}
		time.Sleep(50 * time.Millisecond)
	}
	lock.Close()
	if got := s.converse("builder", strings.NewReplacer("chat-build", "chat-free", "handoff fixture", "second handoff fixture").Replace(chat))[0]; len(got.ChangeID) != 64 {
		t.Fatal(got)
	}
	if files, err := filepath.Glob(filepath.Join(filepath.Dir(path), "workspaces", "*-review-*")); err != nil || len(files) > 0 {
		t.Fatal("review files retained", files, err)
	}
	if strings.Contains(s.run("list"), "private-shell-result") {
		t.Fatal("source in registry")
	}
}
