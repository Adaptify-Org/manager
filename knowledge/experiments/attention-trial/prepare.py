"""Build and check the experiment material, never running a participant's patch."""
from pathlib import Path
import hashlib
import os
import subprocess as sp
import tempfile

ROOT = Path(__file__).resolve().parents[3]
REV = '9dbb6d9630aa6f8026ead16b586e625d03772260'
SPEC = 'knowledge/spec/sections/R3/F2.7-host-status.md'
LIB = 'internal/direct/library_test.go'
AGENT = 'third_party/gohand/internal/loop/agent.go'
NOTE = 'knowledge/recovery.md'
INTEREST = 'interests.txt'
ENV = dict(PATH='/usr/bin:/bin:/usr/sbin:/sbin', LANG='en_US.UTF-8', GIT_CONFIG_NOSYSTEM='1',
           GIT_CONFIG_GLOBAL='/dev/null', GIT_TERMINAL_PROMPT='0')

def sha(data):
    return hashlib.sha256(data).hexdigest()

def git(repo, *args):
    return sp.check_output(['/usr/bin/git', *args], cwd=repo, env=ENV)

def replace_once(text, before, after):
    if text.count(before) != 1:
        raise ValueError('fixture no longer matches pinned source')
    return text.replace(before, after)

def variation(source):
    start = source.index('// Verifies: S2.7.6.\nfunc TestRetryAfterWrite(')
    end = source.index('// Verifies:', start+1)
    probe = source[start:end]
    for before, after in [('TestRetryAfterWrite(', 'TestLongWaitAfterWrite('),
                          ('[]int{503, 400, 429, 500, 502}', '[]int{503}'),
                          ('"Retry-After", "0"', '"Retry-After", "11"')]:
        probe = replace_once(probe, before, after)
    # Keep the original write-count check and replace the retry-success path.
    probe = probe[:probe.index('\t\t\tif code != 503 {')] + '''\t\t\tif err == nil || n.Load() != 2 {
\t\t\t\tt.Fatalf("expected the provider error after two requests, got %v (%d requests)", err, n.Load())
\t\t\t}
\t\t})
\t}
}

'''
    return source[:end] + probe + source[end:]

def materials():
    with tempfile.TemporaryDirectory() as tmp:
        repo = Path(tmp)
        archive = git(ROOT, 'archive', REV)
        sp.run(['/usr/bin/tar','-xf','-'], input=archive, cwd=repo, check=True)
        files = [SPEC, LIB, AGENT, 'internal/direct/engine.go', 'internal/direct/engine_test.go',
                 'internal/direct/session.go', 'internal/direct/session_test.go',
                 'internal/harness/context.go', 'internal/harness/context_test.go']
        base = {f:(repo/f).read_text() for f in files}
        base['README.md'] = '''# Manager harness study copy

Selected source and tests, not a buildable checkout. The shell is offline.
The project agreements are under knowledge/spec. Source markers identify
which agreements a function implements or a test verifies.
'''
        changed = dict(base)
        changed[LIB] = variation(base[LIB])
        (repo/LIB).write_text(changed[LIB])
        # Only the trusted, fixed experiment source is run, before participants start.
        tests = ['TestRetryAfterWrite','TestInterruptedStreamNotRetried','TestGoHandEditRestore',
                 'TestSessionLibrary','TestLongWaitAfterWrite']
        cmd = ['go','test','-count=1','-mod=readonly','-v','./internal/direct','-run','^('+'|'.join(tests)+')$']
        result = sp.run(cmd, cwd=repo, env=dict(os.environ,GOPROXY='off',GOTOOLCHAIN='local',GOWORK='off'),
                        capture_output=True, timeout=60)
        if result.returncode or not all('--- PASS: '+t+' (' in result.stdout.decode() for t in tests):
            raise RuntimeError('Pinned evidence checks failed: '+result.stderr.decode()[-350:])
        changed[NOTE] = '''# Provider recovery after a completed operation

[Agreement S2.7.6](spec/sections/R3/F2.7-host-status.md) ·
[observations](../internal/direct/library_test.go) ·
[transport](../third_party/gohand/internal/loop/agent.go)

In the loopback tests at ''' + REV[:12] + ''' plus the added case, a 503 with
Retry-After: 0 resulted in three model requests, but Retry-After: 11
ended in error after two. Each left exactly one line on disk.
This comparison does not locate the exact cutoff or establish what
happens for every provider. No live gateway was contacted.
'''
        interests = dict(base)
        interests[INTEREST] = '''# Optional private state for the next fresh session, one interest per line.
# Matching knowledge and code excerpts appear in signals.md. No jobs start.
'''
        return {'base':base, 'trace':changed, 'choice':interests, 'both':{**changed, INTEREST:interests[INTEREST]}}

if __name__ == '__main__':
    for name, files in materials().items():
        print(name, len(files), sha(files[LIB].encode())[:12])
