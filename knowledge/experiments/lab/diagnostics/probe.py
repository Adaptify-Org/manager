"""Check the integrated implementation or compare the pre-integration overlays. Never edit the harness or run archived code."""
import hashlib, json, os, pathlib, subprocess, tempfile

here = pathlib.Path(__file__).resolve().parent
root = here.parents[3]
local = 'internal/direct/local.go'
engine = 'internal/direct/engine.go'
claude = 'internal/direct/claude_tools.go'
host = 'third_party/gohand/internal/loop/host.go'
base = {f: (root / f).read_text() for f in [local, engine, claude, host]}
# After integration the original A/B splice would apply the change twice.
# Retain the old experiment for the pre-integration sources only.
if 'return observation.render(output, cmd), edit, nil' in base[engine]:
    print('Integrated local diagnostics: running production regressions (not the historical A/B)', flush=True)
    env = {k: os.environ[k] for k in ('HOME','PATH','TMPDIR') if k in os.environ}
    env.update(GOWORK='off', GOPROXY='off', GOENV='off', GOTOOLCHAIN='local')
    subprocess.run(['go','test','-mod=readonly','-count=1','-run',
                    '^(TestShellObservation.*|TestClaudeBashTimeoutValidation|TestLocalCommand.*|TestOneShotShellLimit)$',
                    './internal/direct'], env=env, cwd=root, check=True, timeout=70)
    raise SystemExit(0)

changed = base.copy()

def edit(f, before, after):
    if changed[f].count(before) != 1:
        raise ValueError(f'Check changed boundary in {f} before sampling')
    changed[f] = changed[f].replace(before, after)

# Keep the *decision* for this call; do not infer it from output or echo arbitrary arguments.
edit(host,'type Invocation struct {','type Invocation struct {\n\tLabDeadlineReason string')
edit(host,'x.Timeout = time.Duration(n) * time.Second\n\t}', '''x.Timeout = time.Duration(n) * time.Second
	} else if err == nil && n > int64(limit) {
		x.LabDeadlineReason = fmt.Sprintf("timeout_s=%d exceeds the %ds host limit", n, limit)
	} else if _, present := args.Get("timeout"); present && get(args,"timeout_s") == nil {
		x.LabDeadlineReason = "unrecognized timeout field; the field is timeout_s"
	}''')
# Local-only, per-invocation fact. An opaque host error or cancellation still follows the original path.
edit(engine,'run := func() (string, error) {\n\t\t\t\tif cmd.Timeout == 0 {','''var observation labObservation
			ctx := context.WithValue(ctx, labObservationKey{}, &observation)
			run := func() (string, error) {
				if cmd.Timeout == 0 {''')
edit(engine,'finish(call, output)\n\t\t\treturn output, edit, nil','''finish(call, output)
			return observation.show(output, cmd), edit, nil''')
edit(local,'result := status + "\\n" + logs.preview(&output)','''if o, _ := parent.Value(labObservationKey{}).(*labObservation); o != nil {
		switch {
		case errors.Is(context.Cause(parent), errToolTimeout): o.request = true
		case ctx.Err() != nil: o.host = true
		case errors.Is(err, exec.ErrWaitDelay): o.wait = cmd.WaitDelay
		default:
			if ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() { o.signal = ws.Signal() }
		}
	}
	result := status + "\\n" + logs.preview(&output)''')
edit(claude,'return nil, nil, errors.New("Manager tool unavailable or denied")','''if name == "bash" && err == errLabTimeoutRange {
				return nil, nil, errLabTimeoutRange
			}
			return nil, nil, errors.New("Manager tool unavailable or denied")''')
edit(claude,' || in.Timeout < 0 || in.Timeout > 120 || len(in.Description) > 1024 {\n\t\t\treturn "", harness.ErrDenied\n\t\t}', ''' || len(in.Description) > 1024 {
			return "", harness.ErrDenied
		}
		if in.Timeout < 0 || in.Timeout > 120 { return "", errLabTimeoutRange }''')

with tempfile.TemporaryDirectory(prefix='manager-diag-') as tmp:
    tmp = pathlib.Path(tmp)
    env = {k: os.environ[k] for k in ('HOME','PATH','TMPDIR') if k in os.environ}
    env.update(GOWORK='off', GOPROXY='off', GOENV='off', GOTOOLCHAIN='local')
    print('input hashes:', {f: hashlib.sha256(s.encode()).hexdigest()[:14] for f,s in base.items()},flush=True)
    for arm in ['plain', 'facts']:
        changes = {'internal/direct/zz_diagnostics_test.go': (here/'diagnostics_test.go.txt').read_text()}
        if arm == 'facts':
            changes.update(changed)
            changes['internal/direct/zz_diagnostics.go'] = (here/'diagnostics.go.txt').read_text()
        overlay = {}
        for f, text in changes.items():
            copy = tmp / pathlib.Path(f).name
            copy.write_text(text)
            overlay[str(root / f)] = str(copy)
        (tmp/'overlay.json').write_text(json.dumps({'Replace':overlay}))
        print(arm,flush=True)
        subprocess.run(['go','test','-mod=readonly','-count=1','-overlay='+str(tmp/'overlay.json'),'-v','-run','^(TestLabDiagnostics.*|TestLocalCommand|TestLocalCommandScriptNotInArgv|TestOneShotShellLimit)$','./internal/direct'],env={**env,'LAB_DIAGNOSTICS':arm},cwd=root,check=True,timeout=70)
    assert all((root / f).read_text() == s for f,s in base.items())
