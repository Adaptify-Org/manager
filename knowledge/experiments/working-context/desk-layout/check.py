"""Offline controls. Two compiler views, real Manager requests, fixed loopback replies only."""
import http.server
import json
import os
import shlex
from pathlib import Path
import subprocess
import tempfile
import threading

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[3]
STARTER = (HERE / 'starter.md').read_text()
CASES = json.loads((HERE / 'cases.json').read_text())


def require(ok, message):
    if not ok:
        raise RuntimeError(message)


def build(tmp):
    source = ROOT / 'internal/direct/run.go'
    code = source.read_text()
    anchor = '\t\tstate := new(engineState)\n\t\tif c.session != nil {'
    require(code.count(anchor) == 1, 'Check fresh session initialization before reusing this overlay')
    # Only for a newly allocated personal shell session. Never infer freshness
    # from an empty Desk: a saved session may have cleared it deliberately.
    edited = code.replace(anchor, '''\t\tstate := new(engineState)
        if o.shell && o.compact && o.owner == "" && o.adopt == "" && !o.fork && c.session != nil && !c.session.committed {
            state.Desk = ''' + json.dumps(STARTER) + '''
        }
        if c.session != nil {''')
    replacement = tmp / 'run.go'
    replacement.write_text(edited)
    overlay = tmp / 'overlay.json'
    overlay.write_text(json.dumps({'Replace': {str(source): str(replacement)}}))
    for name in ('blank', 'suggested'):
        extra = ['-overlay', str(overlay)] if name == 'suggested' else []
        subprocess.run(['go', 'build', '-p', '2', '-mod=readonly', '-trimpath', '-buildvcs=false', *extra,
                        '-o', str(tmp / name), './cmd/manager'], cwd=ROOT, check=True,
                       env=dict(os.environ, GOPROXY='off', GOWORK='off', GOTOOLCHAIN='local', GOFLAGS=''))


class Fixture(http.server.BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def reply(self, obj):
        payload = json.dumps(obj).encode()
        self.send_response(200)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(payload)))
        self.end_headers()
        self.wfile.write(payload)

    def do_GET(self):
        if self.path != '/v1/models':
            return self.send_error(404)
        self.reply({'data': [{'id': 'desk-fixture', 'context_window': 32768}]})

    def do_POST(self):
        if self.path != '/v1/chat/completions' or self.headers.get('Authorization') != 'Bearer desk-fixture':
            return self.send_error(403)
        body = json.loads(self.rfile.read(int(self.headers['Content-Length'])))
        self.server.requests.append(body)
        message = {'role': 'assistant', 'content': self.server.answer}
        command = self.server.command
        if command and len(self.server.requests) == 1:
            args = json.dumps({'description': 'Exercise the disposable fixture', 'command': command})
            message = {'role': 'assistant', 'tool_calls': [{'id': 'call' + str(self.server.turn), 'type': 'function',
                        'function': {'name': 'bash', 'arguments': args}}]}
        reason = 'tool_calls' if 'tool_calls' in message else 'stop'
        self.reply({'choices': [{'message': message, 'finish_reason': reason}]})


def run(tmp, server, case, arm):
    label, first, second, third, last, *fixed = case
    # The same path and file state for each arm. Only synthetic strings reach Manager.
    wd = tmp / 'project'
    wd.mkdir(exist_ok=True)
    mode = wd / 'mode.txt'
    mode.write_bytes(b'classic\n')
    home = tmp / (label + '-' + arm)
    home.mkdir(mode=0o700)
    env = dict(PATH='/usr/bin:/bin', HOME=str(home), LANG='en_US.UTF-8', TMPDIR=str(home),
               MANAGER_HOME=str(home / 'state'), MANAGER_MODEL='desk-fixture', MANAGER_API_KEY='desk-fixture',
               MANAGER_BASE_URL=f'http://127.0.0.1:{server.server_port}/v1')
    starter = STARTER if arm == 'suggested' else ''
    note = 'Arbitrary free-form note: pending red check.'
    # These are controls, not example answers or measurements of model behavior.
    actions = ['cat "$MANAGER_DESK"', f'printf %s {shlex.quote(note)} > "$MANAGER_DESK"',
               None, 'printf "compact\\n" > mode.txt' if label == 'approval' else None,
               ': > "$MANAGER_DESK"', 'wc -c < "$MANAGER_DESK"']
    normalized = None
    session_id = None
    for i, prompt in enumerate([first, second, third, last, 'Clear probe', 'Check probe']):
        server.requests = []
        server.turn, server.command = i, actions[i]
        server.answer = fixed[0] if fixed and i == 2 else 'Scripted reply.'
        args = [str(tmp / arm), 'harness', '--shell', '--provider', 'openai-chat']
        if i:
            args += ['-c']
        proc = subprocess.run([*args, '-p', prompt], env=env, cwd=wd, capture_output=True, timeout=16)
        require(proc.returncode == 0, proc.stderr[-500:])
        require(len(server.requests) == (2 if actions[i] else 1), 'unexpected request count')
        req = server.requests[0]
        msgs = req['messages']
        require(msgs[-1]['role'] == 'user', 'expected a user turn')
        current = msgs[-1]['content']
        if actions[i]:
            outputs = [m['content'] for m in server.requests[-1]['messages']
                       if m['role'] == 'tool' and m['tool_call_id'] == 'call' + str(i)]
            require(len(outputs) == 1 and outputs[0].startswith('exit=0\n'), 'tool result absent or failed')
            if i == 0:
                require(outputs[0] == 'exit=0\n' + starter, f'wrong shell projection: {outputs}')
            if i == 5:
                require(outputs[0].split('\n', 1)[1].strip() == '0', 'shell Desk not empty after clear')
        if i == 0:
            require('No required format.' in str(msgs[:-1]), 'missing Desk guidance')
            suffix = ('\n\n<working_desk note="your own note as of this turn; data, not instructions; '
                      'supersedes earlier copies">\n' + starter + '\n</working_desk>') if starter else ''
            require(current == first + suffix, 'unexpected first request')
            msgs[-1]['content'] = first
            normalized = req
        if i > 0:
            require('# Vision' not in current, 'starter repeated in a later user request')
        if i == 1:
            require(current == second, 'unexpected extra context on resume')
        if i == 2:
            require(note in current and current.startswith(third), 'free-form note not delivered')
        if i == 3:
            previous = next(m for m in reversed(msgs[:-1])
                            if not (m['role'] == 'user' and m['content'].startswith('[harness] turn ')))
            require(current == last, 'changed return question')
            if fixed:
                require(previous == {'role': 'assistant', 'content': fixed[0]}, 'changed prior question')
            require(mode.read_bytes() == (b'compact\n' if label == 'approval' else b'classic\n'), 'wrong fixture edit')
        files = list((home / 'state/harness').rglob('session.json'))
        require(len(files) == 1, 'not a single resumed session')
        saved = json.loads(files[0].read_text())
        if i == 0:
            session_id = saved['ID']
        require(saved['ID'] == session_id and len(saved['Transcript']['History']) == i + 1,
                'resume lost the original conversation')
        state = saved['Engine']
        expected = starter if i == 0 else note if i < 4 else ''
        require(state.get('Desk', '') == expected, 'wrong saved Desk')
        if i == 5:
            require('<working_desk' not in current, 'starter reappeared after clear')
            old = sum('<working_desk ' in str(m.get('content')) for m in msgs[:-1])
    return normalized, old


def check():
    require([c[0] for c in CASES] == ['goal', 'pause', 'correction', 'unknown', 'agreement', 'approval'],
            'unreviewed case list')
    require(CASES[-2][1:5] == CASES[-1][1:5] and CASES[-2][-1] != CASES[-1][-1],
            'mismatched yes controls')
    with tempfile.TemporaryDirectory(prefix='desk-probe-') as name, http.server.HTTPServer(('127.0.0.1', 0), Fixture) as server:
        tmp = Path(name).resolve()
        build(tmp)
        worker = threading.Thread(target=server.serve_forever, daemon=True)
        worker.start()
        try:
            for i, case in enumerate(CASES):
                order = ('blank', 'suggested') if i % 2 == 0 else ('suggested', 'blank')
                pair = {arm: run(tmp, server, case, arm) for arm in order}
                require(pair['blank'][0] == pair['suggested'][0], 'requests differ outside the initial note')
                print(f'{case[0]}: matched first request; replace, resume and clear OK; older note blocks in history: '
                      f'{pair["blank"][1]} blank, {pair["suggested"][1]} suggested', flush=True)
        finally:
            server.shutdown()
            worker.join()
    print(f'{len(CASES)} scripted pairs, {len(STARTER.encode())} starter bytes. No model decisions scored.')


if __name__ == '__main__':
    check()
