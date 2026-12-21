//go:build workstudy

// Characterization probes for the working tree, not product requirements.
// All leases, grants and marks live in temporary registries. No provider.
package study

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"manager/agent"
	"manager/internal/board"
	"manager/runtime"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func fixture(t *testing.T) (*runtime.Host, string, runtime.InboxAddress) {
	t.Helper()
	home := filepath.Join(t.TempDir(), "state")
	host, err := runtime.Open(home, "/unused")
	check(t, err)
	team, err := agent.Load("../../../../../examples/swarm/compose.yaml")
	check(t, err)
	zero := uint64(0)
	rev, err := host.Apply(team, &zero)
	check(t, err)
	if rev != 1 {
		t.Fatal("expected disposable registration")
	}
	addr, err := runtime.BoardAddress("work", strings.Repeat("d", 64))
	check(t, err)
	return host, home, addr
}

func open(t *testing.T, h *runtime.Host, addr runtime.InboxAddress, name, session string) *runtime.Harness {
	t.Helper()
	a, err := h.OpenBoardHarness(t.Context(), name, 1, addr, ".", session)
	check(t, err)
	t.Cleanup(a.Close)
	return a
}

func post(t *testing.T, a *runtime.Harness, input string) board.Mark {
	t.Helper()
	data, err := a.Call(t.Context(), "board", input)
	check(t, err)
	var m board.Mark
	check(t, json.Unmarshal([]byte(data), &m))
	return m
}

func snapshot(t *testing.T, h *runtime.Host) runtime.Registry {
	t.Helper()
	r, err := h.Snapshot()
	check(t, err)
	return r
}

func TestTwoGoalsSameQuestion(t *testing.T) {
	h, _, addr := fixture(t)
	a := open(t, h, addr, "steward", "1111111111111111")
	check(t, a.SetWorking(true))
	var goals, questions, links []string
	for _, title := range []string{"Survive terminal disconnect", "Recover after reboot"} {
		g := post(t, a, fmt.Sprintf(`{"goal":{"text":%q}}`, title))
		post(t, a, fmt.Sprintf(`{"take":%q}`, g.GoalID))
		n := post(t, a, `{"invite":{"actor":"edda","text":"Can you verify this?"}}`)
		if again := post(t, a, `{"invite":{"actor":"edda","text":"Can you verify this?"}}`); again != n {
			t.Fatal("identical retry changed the need")
		}
		links = append(links, n.GoalID)
		goals = append(goals, g.GoalID)
		questions = append(questions, n.NeedID)
		post(t, a, fmt.Sprintf(`{"drop":%q}`, g.GoalID))
	}
	check(t, a.SetWorking(false))
	r := snapshot(t, h)
	view, err := h.OpenInbox(&r, "edda").BoardSnapshot(addr)
	check(t, err)
	if goals[0] == goals[1] || len(view.Goals) != 2 || questions[0] == "" || questions[1] == "" {
		t.Fatal("invalid fixture")
	}
	linked := links[0] == goals[0] && links[1] == goals[1]
	t.Logf("goals=%d open questions=%d same need ID=%v; both linked=%v; recipient offline=%v", len(view.Goals), len(view.Needs), questions[0] == questions[1], linked, r.Live("edda") == nil)
	if linked {
		if questions[0] == questions[1] || len(view.Needs) != 2 {
			t.Fatal("linked questions merged")
		}
	} else if links[0] != "" || links[1] != "" || len(view.Needs) != 1 || questions[0] != questions[1] {
		t.Fatal("observations changed; revisit the comparison")
	}
	if os.Getenv("LAZY_WORK_EXPECT_LINK") == "1" && !linked {
		t.Fatal("variant did not preserve goal links")
	}
	if r.Live("edda") != nil {
		t.Fatal("invitation started a process")
	}
	if !linked {
		return
	}
	// Neither the answering Actor nor the operator should replace the original goal.
	b := open(t, h, addr, "edda", "2222222222222222")
	check(t, b.SetWorking(true))
	post(t, b, fmt.Sprintf(`{"take":%q}`, goals[1]))
	answer := post(t, b, fmt.Sprintf(`{"answer":{"id":%q,"text":"Disconnect only"}}`, questions[0]))
	check(t, b.SetWorking(false))
	box := h.OpenInbox(&r, "steward")
	_, err = box.OperatorGoal(addr, "done", goals[0], board.Proposal{})
	check(t, err)
	if _, err = box.OperatorGoal(addr, "forget", goals[0], board.Proposal{}); err == nil {
		t.Fatal("open question orphaned")
	}
	end, err := box.OperatorNeed(addr, "", board.Input{Resolve: &questions[0]})
	check(t, err)
	view, err = box.BoardSnapshot(addr)
	check(t, err)
	if answer.GoalID != goals[0] || end.GoalID != goals[0] || len(view.Needs) != 1 || view.Needs[0].GoalID != goals[1] {
		t.Fatal("answer or resolution crossed work")
	}
	t.Log("answer followed original question despite another live goal; resolution left the other question open")
}

// Capacity is 2. One operator and one unrelated worker fill both slots.
func TestPairWhileBusy(t *testing.T) {
	h, _, addr := fixture(t)
	a := open(t, h, addr, "steward", "1111111111111111")
	b := open(t, h, addr, "edda", "2222222222222222")
	c := open(t, h, addr, "kb", "3333333333333333")
	check(t, a.SetWorking(true))
	post(t, a, `{"invite":{"actor":"edda","text":"Old invitation"}}`)
	check(t, a.SetWorking(false))
	q, err := a.ReviewExchange("edda")
	check(t, err)
	check(t, q.Confirm())
	check(t, a.SetWorking(true))
	check(t, c.SetWorking(true))
	n := post(t, a, `{"invite":{"actor":"edda","text":"Current invitation"}}`)
	wake, err := b.AdmitBoardTurn()
	check(t, err)
	r := snapshot(t, h)
	if wake != nil || r.Live("edda").Listening.Remaining != 1 {
		t.Fatal("full team launched or spent a turn")
	}
	check(t, c.SetWorking(false))
	wake, err = b.AdmitBoardTurn()
	check(t, err)
	if wake == nil || wake.NeedID != n.NeedID || wake.Kind != "need" || wake.Shell {
		t.Fatal("incorrect peer admission", wake)
	}
	_, err = b.RunBoardTurn(t.Context(), wake, func(ctx context.Context) (string, error) {
		text, err := b.Call(ctx, "board", `{}`)
		check(t, err)
		if strings.Contains(text, "Old invitation") || !strings.Contains(text, "Current invitation") {
			t.Fatal("bad thread boundary")
		}
		if _, err := b.Call(ctx, "board", `{"finding":"Unrelated contribution"}`); err == nil {
			t.Fatal("unrelated write accepted")
		}
		return b.Call(ctx, "board", fmt.Sprintf(`{"answer":{"id":%q,"text":"No reboot evidence"}}`, n.NeedID))
	})
	check(t, err)
	check(t, a.SetWorking(false))
	reply, err := a.AdmitBoardTurn()
	check(t, err)
	if reply == nil || reply.NeedID != n.NeedID || reply.Kind != "answer" || reply.Shell {
		t.Fatal("incorrect return turn", reply)
	}
	_, err = a.RunBoardTurn(t.Context(), reply, func(context.Context) (string, error) { return "observed, not resolved", nil })
	check(t, err)
	for _, name := range []string{"steward", "edda"} {
		p := snapshot(t, h).Live(name)
		if len(p.Wakes) != 1 || p.Wakes[0].State != "finished" || p.Listening.Remaining != 0 || p.Working {
			t.Fatal("expected one debit and completion per side", name)
		}
	}
	t.Log("busy → no debit; freed slot → one reply and one continuation; no implicit resolution")
}

func TestStalePreview(t *testing.T) {
	h, _, addr := fixture(t)
	a := open(t, h, addr, "steward", "1111111111111111")
	b := open(t, h, addr, "edda", "2222222222222222")
	q, err := a.ReviewExchange("edda")
	check(t, err)
	b.Close()
	open(t, h, addr, "edda", "3333333333333333")
	if q.Confirm() == nil || snapshot(t, h).Live("edda").Listening != nil {
		t.Fatal("replacement inherited a preview")
	}
	t.Log("replaced peer refused; no grant transferred")
}

func allowOne(t *testing.T, h *runtime.Host) {
	t.Helper()
	p := snapshot(t, h).Live("edda")
	check(t, h.Listen(p.Actor, p.ID, &runtime.Participation{From: []string{"steward"}, Until: time.Now().Add(time.Minute), Remaining: 1}))
}

// A subprocess exits abruptly on either side of a simulated external effect.
// The only witness is its output pipe; Manager never sees the marker.
func TestInterruptedBoardTurn(t *testing.T) {
	const childExit = 42
	if side := os.Getenv("LAZY_WORK_PROBE_CHILD"); side != "" {
		var cfg struct {
			Home    string
			Address runtime.InboxAddress
		}
		decoder := json.NewDecoder(os.Stdin)
		check(t, decoder.Decode(&cfg))
		h, err := runtime.Open(cfg.Home, "/unused")
		check(t, err)
		b := open(t, h, cfg.Address, "edda", "2222222222222222")
		if side == "paired" {
			// Signal readiness over the child's output. Only the parent has
			// the operator's sending lease. Wait for its explicit go-ahead.
			fmt.Println("ready")
			var start bool
			check(t, decoder.Decode(&start))
			if !start {
				t.Fatal("not started")
			}
		} else {
			allowOne(t, h)
		}
		turn, err := b.AdmitBoardTurn()
		check(t, err)
		if turn == nil || turn.Shell || snapshot(t, h).Live("edda").Listening.Remaining != 0 {
			t.Fatal("expected consumed grant")
		}
		if side == "before" {
			os.Exit(childExit)
		}
		_, err = b.RunBoardTurn(t.Context(), turn, func(context.Context) (string, error) {
			// No provider or shell. Abrupt exit bypasses both Close and the receipt.
			fmt.Println("external effect")
			os.Exit(childExit)
			return "", nil
		})
		t.Fatal("unexpected return from fixture", err)
	}
	for _, side := range []string{"before", "after", "paired"} {
		t.Run(side, func(t *testing.T) {
			h, home, addr := fixture(t)
			a := open(t, h, addr, "steward", "1111111111111111")
			if side == "paired" {
				open(t, h, addr, "kb", "4444444444444444")
				k := snapshot(t, h).Live("kb")
				check(t, h.Listen(k.Actor, k.ID, &runtime.Participation{From: []string{"steward"}, Until: time.Now().Add(time.Minute), Remaining: 2}))
			}
			cfg := map[string]any{"Home": home, "Address": addr}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestInterruptedBoardTurn$")
			cmd.Env = []string{"LAZY_WORK_PROBE_CHILD=" + side}
			in, err := cmd.StdinPipe()
			check(t, err)
			defer in.Close()
			outPipe, err := cmd.StdoutPipe()
			check(t, err)
			cmd.Stderr = os.Stderr
			check(t, cmd.Start())
			defer func() {
				if cmd.ProcessState == nil {
					cancel()
					_ = cmd.Wait()
				}
			}()
			encoder := json.NewEncoder(in)
			reader := bufio.NewReader(outPipe)
			if side == "paired" {
				check(t, encoder.Encode(cfg))
				ready, err := reader.ReadString('\n')
				check(t, err)
				if ready != "ready\n" {
					t.Fatal(ready)
				}
				preview, err := a.ReviewExchange("edda")
				check(t, err)
				check(t, preview.Confirm())
			}
			check(t, a.SetWorking(true))
			n := post(t, a, `{"invite":{"actor":"edda","text":"Check disconnect"}}`)
			check(t, a.SetWorking(false))
			if side == "paired" {
				check(t, encoder.Encode(true))
			} else {
				check(t, encoder.Encode(cfg))
			}
			out, err := io.ReadAll(reader)
			check(t, err)
			err = cmd.Wait()
			if err == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != childExit {
				t.Fatalf("worker: %v: %s", err, out)
			}
			effects := strings.Count(string(out), "external effect")
			if effects != map[string]int{"before": 0, "after": 1, "paired": 1}[side] {
				t.Fatal(string(out))
			}
			passive, err := runtime.ReadStatus(home)
			check(t, err)
			r := snapshot(t, h)
			p := r.Processes[len(r.Processes)-1]
			if p.Actor != "edda" || p.Status != "exited" || p.Listening != nil || p.Working || len(p.Wakes) != 1 || p.Wakes[0].State != "interrupted" || p.Wakes[0].NeedID != n.NeedID {
				t.Fatal("missing interrupted attempt")
			}
			b := open(t, h, addr, "edda", "3333333333333333")
			if side == "paired" {
				live := snapshot(t, h)
				if live.Live("edda").Listening != nil {
					t.Fatal("replacement inherited a grant")
				}
				_, err := a.ReviewExchange("edda")
				had := passive.Live("steward").Listening != nil
				has := live.Live("steward").Listening != nil
				t.Logf("stale sender grant: passive=%v committed=%v; fresh review refused=%v", had, has, err != nil)
				for _, reg := range []runtime.Registry{passive, live} {
					if g := reg.Live("kb").Listening; g == nil || g.Remaining != 2 || len(g.From) != 1 || g.From[0] != "steward" {
						t.Fatal("unrelated permission changed")
					}
				}
				if had != has || has != (err != nil) || (os.Getenv("LAZY_WORK_EXPECT_CLEAN") == "1" && has) {
					t.Fatal("unexpected paired recovery state")
				}
				check(t, a.PauseParticipation())
				if _, err := a.ReviewExchange("edda"); err != nil {
					t.Fatal("cannot recover after pause", err)
				}
			}
			allowOne(t, h)
			next, err := b.AdmitBoardTurn()
			check(t, err)
			if next != nil || snapshot(t, h).Live("edda").Listening.Remaining != 1 {
				t.Fatal("previously consumed need replayed")
			}
			view, err := h.OpenInbox(&r, "steward").BoardSnapshot(addr)
			check(t, err)
			if len(view.Needs) != 1 || len(view.Claims) != 0 {
				t.Fatal("recovery lost the question or stranded a claim")
			}
			t.Logf("witness effects=%d; registry=%s/%s; open needs=1; re-admissions=0", effects, p.Status, p.Wakes[0].State)
		})
	}
}

// A fresh peer must be able to resolve "this" from the admitted read alone.
// A separately authorized, general Board snapshot is not the invited turn's view.
func TestWhatPeerReceives(t *testing.T) {
	for name, title := range map[string]string{"detach": "Survive terminal disconnect", "reboot": "Recover after machine reboot"} {
		t.Run(name, func(t *testing.T) { probePeerView(t, title) })
	}
}

func probePeerView(t *testing.T, title string) {
	h, _, addr := fixture(t)
	a := open(t, h, addr, "steward", "1111111111111111")
	b := open(t, h, addr, "edda", "2222222222222222")
	check(t, a.SetWorking(true))
	post(t, a, `{"goal":{"text":"Other objective"}}`)
	g := post(t, a, fmt.Sprintf(`{"goal":{"text":%q}}`, title))
	post(t, a, fmt.Sprintf(`{"take":%q}`, g.GoalID))
	post(t, a, `{"finding":"Do not preload this mark"}`)
	question := "Can you verify this?"
	if os.Getenv("LAZY_WORK_CRITERION") == "1" {
		switch filepath.Base(t.Name()) {
		case "detach":
			question = "Can you verify this? Disconnect the terminal during a job. The same job must keep progressing and finish exactly once without a new prompt."
		case "reboot":
			question = "Can you verify this? After a machine reboot, a queued job without a grant must still be waiting, with no worker started."
		}
	}
	n := post(t, a, fmt.Sprintf(`{"invite":{"actor":"edda","text":%q}}`, question))
	check(t, a.SetWorking(false))
	allowOne(t, h)
	turn, err := b.AdmitBoardTurn()
	check(t, err)
	if turn == nil || turn.NeedID != n.NeedID || turn.Shell {
		t.Fatal("wrong admission")
	}
	data, err := b.RunBoardTurn(t.Context(), turn, func(ctx context.Context) (string, error) { return b.Call(ctx, "board", `{}`) })
	check(t, err)
	var view board.View
	check(t, json.Unmarshal([]byte(data), &view))
	if len(view.Needs) != 1 || view.Needs[0].Text != n.Text || strings.Contains(data, "Other objective") || strings.Contains(data, "Do not preload") {
		t.Fatal("thread not isolated")
	}
	id := view.Needs[0].GoalID == g.GoalID
	hasIntent := len(view.Goals) == 1 && view.Goals[0].GoalID == g.GoalID && view.Goals[0].Text == g.Text
	if len(view.Goals) != 0 && !hasIntent {
		t.Fatal("unexpected goal payload")
	}
	if os.Getenv("LAZY_WORK_EXPECT_LINK") == "1" && !id {
		t.Fatal("peer did not see selected goal ID")
	}
	if os.Getenv("LAZY_WORK_EXPECT_INTENT") == "1" && !hasIntent {
		t.Fatal("missing selected intent")
	}
	if path := os.Getenv("LAZY_WORK_SAVE_SYNTHETIC"); path != "" {
		// Explicit opt-in; record only the fixture's isolated turn in a new file.
		f, err := os.OpenFile(filepath.Join(path, filepath.Base(t.Name())+".json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		check(t, err)
		_, err = f.WriteString(data)
		check(t, err)
		check(t, f.Close())
	}
	t.Logf("fresh peer: question=%q goal ID=%v intent text=%v other goal=false finding=false", n.Text, id, hasIntent)
}
