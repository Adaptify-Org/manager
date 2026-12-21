"""Exercise the actual CLI, private tmux windows and Board. Local fixture only."""
import fcntl
import http.server
import json
import os
from pathlib import Path
import pty
import re
import select
import struct
import subprocess
import sys
import tempfile
import termios
import threading
import time


EXAMPLE = Path(__file__).resolve().parent
BINARY = Path(sys.argv[1]).resolve()
started = threading.Event()
finish = threading.Event()
calls = []
automatic = False


class Model(http.server.BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def reply(self, body, mime='application/json'):
        self.send_response(200)
        self.send_header('Content-Type', mime)
        self.end_headers()
        self.wfile.write(body.encode())

    def do_GET(self):
        assert self.path == '/v1/models'
        self.reply('{"data":[{"id":"fixture","context_window":65536}]}')

    def do_POST(self):
        data = self.rfile.read(int(self.headers['content-length'])).decode()
        request = json.loads(data)
        assert self.path == '/v1/chat/completions'
        assert self.headers['Authorization'] == 'Bearer test-only'
        n = len(calls)
        calls.append(data)
        if n == 0:
            assert 'private-steward-context' in data and 'manager_board' not in data
            self.reply('{"choices":[{"message":{"role":"assistant","content":"original"},"finish_reason":"stop"}]}')
            return
        assert 'manager_board' in data and 'manager_send' not in data
        assert request['stream']
        action = None
        if n == 1:
            assert 'private-steward-context' in data and 'Actor steward' in data
            started.set()
            assert finish.wait(10)
            question = 'What did the independent check show?'
            action = {'invite': {'actor': 'edda', 'text': question}} if automatic else {'need': question}
        elif n == 2:
            assert 'need_id' in data
        elif n in (3, 4, 5):
            assert 'private-steward-context' not in data
            if not automatic:
                assert {t['function']['name'] for t in request['tools']} == {'manager_list', 'manager_board'}
                assert 'private-working-directory' not in data
            if automatic:
                assert 'Board event for edda' in data and 'unrelated' not in data
                assert [t['function']['name'] for t in request['tools']] == ['manager_board']
            else:
                assert 'Actor edda' in data
            if n == 3:
                action = {}
            elif n == 4:
                assert 'independent check' in data
                result = next(m['content'] for m in request['messages'] if m['role'] == 'tool' and 'independent check' in m['content'])
                notes = json.loads(result)
                action = {'answer': {'id': notes['needs'][0]['need_id'], 'text': 'Independently checked.'}}
        elif n == 6:
            assert 'private-steward-context' in data and 'completed-2' in data
            if automatic:
                assert 'Board event for steward' in data and 'unrelated' not in data
                assert [t['function']['name'] for t in request['tools']] == ['manager_board']
            action = {}
        elif n == 7:
            assert 'Independently checked.' in data
        else:
            raise AssertionError('unexpected model request')
        delta = {'content': 'completed-' + str(n)}
        if action is not None:
            fn = {'name': 'manager_board', 'arguments': json.dumps(action)}
            delta = {'tool_calls': [{'id': 'tool-' + str(n), 'index': 0, 'type': 'function', 'function': fn}]}
        event = {'choices': [{'index': 0, 'delta': delta, 'finish_reason': 'tool_calls' if action is not None else 'stop'}]}
        self.reply('data: ' + json.dumps(event) + '\n\ndata: [DONE]\n\n', 'text/event-stream')


def wait_for(check, seconds=8):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        value = check()
        if value:
            return value
        time.sleep(0.08)
    raise AssertionError('condition timed out after %d model requests' % len(calls))


def check(root, url):
    home = root / 'state'
    first, second = root / 'first', root / 'second'
    first.mkdir()
    second.mkdir()
    (second / 'AGENTS.md').write_text('private-working-directory')
    env = dict(PATH='/usr/bin:/bin', HOME=str(root), TERM='xterm-256color', LANG='en_US.UTF-8',
               MANAGER_HOME=str(home), MANAGER_BASE_URL=url + '/v1', MANAGER_API_KEY='test-only', MANAGER_MODEL='fixture')

    def run(*args, cwd=first, fail=False):
        p = subprocess.run([BINARY, *args], env=env, cwd=cwd, text=True, capture_output=True, timeout=15)
        assert (p.returncode != 0) == fail, (args, p.stdout, p.stderr)
        return p.stdout + p.stderr

    def status(name):
        rows = json.loads(run('-p', 'smoke', 'ps', '--json'))['actors']
        return next(row for row in rows if row['actor'] == name)

    def view():
        return json.loads(run('-p', 'smoke', 'board', 'steward', 'work', 'shared', '--json'))

    def start(actor, *extra, **options):
        mode = '--board-only' if actor == 'edda' else '--shell'
        return run('actor', 'open', 'smoke', actor, mode, '--provider', 'openai-chat', '--detach', *extra, **options)

    def attach(actor, text):
        pid, master = pty.fork()
        if pid == 0:
            os.chdir(root)
            os.execve(BINARY, [str(BINARY), 'actor', 'attach', 'smoke', actor], env)
        try:
            fcntl.ioctl(master, termios.TIOCSWINSZ, struct.pack('HHHH', 38, 128, 0, 0))
            buf = bytearray()

            def present():
                if select.select([master], [], [], 0.1)[0]:
                    buf.extend(os.read(master, 65536))
                return (actor + ' · Actor').encode() in buf or (actor.encode() in buf and (b'Live' in buf or b'Board only' in buf))

            wait_for(present)
            os.write(master, text.encode() + b'\r\r')
            if not finish.is_set():
                assert started.wait(6), 'provider did not receive first Actor turn'
                assert status(actor)['activity'] == 'working' and view()['claims'][0]['actor'] == actor
            else:
                wait_for(lambda: len(calls) >= (6 if actor == 'edda' else 8))
        finally:
            os.close(master)  # real terminal hangup, not /quit
            os.waitpid(pid, 0)

    def stop(name):
        row = status(name)
        if 'process' in row:
            run('-p', 'smoke', 'stop', row['process'])

    run('-p', 'smoke', 'compose', 'apply', str(EXAMPLE / 'compose.yaml'))
    try:
        out = run('harness', '--shell', '-p', 'private-steward-context')
        original = re.search(r'Session ([0-9a-f]{16})', out)[1]
        start('steward', '--adopt', original)
        start('edda', cwd=second)
        assert status('edda')['board_only'] and not status('steward').get('board_only')
        assert 'cannot accept' in run('actor', 'listen', 'smoke', 'edda', '--from', 'steward', '--for', '1m', '--turns', '1', '--allow-shell', fail=True)
        assert 'already online' in start('steward', fail=True)
        assert status('edda')['activity'] == 'idle' and not view()['claims'] and len(calls) == 1
        if automatic:
            run('actor', 'listen', 'smoke', 'edda', '--from', 'steward', '--for', '1m', '--turns', '1')
            run('actor', 'listen', 'smoke', 'steward', '--from', 'edda', '--for', '1m', '--turns', '1')
            subprocess.run([BINARY, '-p', 'smoke', 'board', 'steward', 'work', 'shared', 'need', '.'],
                           input='unrelated', text=True, cwd=first, env=env, check=True, stdout=subprocess.PIPE)
        attach('steward', 'Check this with Edda')
        assert status('steward')['activity'] == 'working'
        finish.set()
        if automatic:
            # Both automatic turns run without an attached terminal. No
            # tmux keystrokes, manual answer, or operator 'continue'.
            wait_for(lambda: len(calls) >= 8, 15)
            for name in ('edda', 'steward'):
                wait_for(lambda: status(name)['activity'] == 'idle')
                assert status(name)['last_board_turn']['state'] == 'finished', status(name)
            thread = view()['needs'][1:]
            assert len(thread) == 2 and thread[0]['to'] == 'edda'
            assert thread[1]['actor'] == 'edda' and thread[0]['need_id'] == thread[1]['need_id']
            run('actor', 'listen', 'smoke', 'edda', '--from', 'steward', '--for', '1m', '--turns', '2')
            run('actor', 'pause', 'smoke', 'edda')
            stop('steward')
            start('steward', '-c')
            assert 'listening' not in status('steward')
            run('actor', 'listen', 'smoke', 'steward', '--from', 'edda', '--for', '1m', '--turns', '1')
            time.sleep(2.2)
            assert len(calls) == 8 and status('steward')['listening']['remaining'] == 1
            assert 'private-steward-context' not in str(view()) and not view()['claims']
            print('PASS: detached Board invite → independent answer → original session continuation, no shell, no replay after restart')
            return
        wait_for(lambda: status('steward')['activity'] == 'idle')
        assert view()['needs'][0]['actor'] == 'steward' and not view()['claims']
        stop('steward')
        attach('edda', 'Read and answer the Board question')
        wait_for(lambda: status('edda')['activity'] == 'idle')
        assert view()['needs'][1]['actor'] == 'edda'
        stop('edda')
        start('steward', '-c')
        attach('steward', 'Read the new evidence')
        wait_for(lambda: status('steward')['activity'] == 'idle')
        assert len(calls) == 8 and 'completed-7' not in run('-p', 'smoke', 'history', 'steward')
        assert 'private-steward-context' not in str(view())
        assert len(list(home.glob('harness/*/*/session.json'))) == 3
        print('PASS: closed session adoption, exclusive lease, two windows, terminal loss during work, Board need/answer, stop and cold resume')
    finally:
        finish.set()
        for name in ('steward', 'edda'):
            stop(name)


with http.server.ThreadingHTTPServer(('127.0.0.1', 0), Model) as server:
    threading.Thread(target=server.serve_forever, daemon=True).start()
    try:
        for automatic in (False, True):
            started.clear()
            finish.clear()
            calls.clear()
            with tempfile.TemporaryDirectory(prefix='swarm-', dir='/tmp') as tmp:
                check(Path(tmp), 'http://127.0.0.1:%d' % server.server_port)
    finally:
        server.shutdown()
