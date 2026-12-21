"""Drop the outer terminal during real turns. Only a scripted loopback provider is used."""
import http.server
import json
import os
from pathlib import Path
import shutil
import subprocess as sp
import sys
import tempfile
import threading
import time

from check import Model


class WindowModel(Model):
    def do_POST(self):
        assert self.headers['Authorization'] == 'Bearer window-test-only'
        request = json.loads(self.rfile.read(int(self.headers['content-length'])))
        self.server.calls.append(request)
        n = len(self.server.calls)
        delta = {'content': 'Fixture answer ' + str(n)}
        if n in (1, 3):
            # Hold until the controlling terminal has actually gone away.
            assert self.server.release.wait(timeout=20)
            self.server.release.clear()
            script = 'test -f "$MANAGER_TASK" && echo first > first-check'
            if n == 3:
                script = 'test -f "$MANAGER_TASK" && echo task > task-check'
            fn = {'name': 'bash', 'arguments': json.dumps({'command': script, 'description': 'Check working folder'})}
            delta = {'tool_calls': [{'id': 'tool-'+str(n), 'index': 0, 'type': 'function', 'function': fn}]}
        event = {'choices': [{'index': 0, 'delta': delta, 'finish_reason': 'tool_calls' if 'tool_calls' in delta else 'stop'}]}
        self.reply('data: '+json.dumps(event)+'\n\ndata: [DONE]\n\n', 'text/event-stream')


def check(root, binary, server):
    state, repo = root/'home', root/'repo'
    repo.mkdir()
    tmux = shutil.which('tmux')
    env = dict(PATH='/usr/bin:/bin', HOME=str(root), TERM='xterm-256color', LANG='en_US.UTF-8', SHELL='/bin/sh',
               MANAGER_HOME=str(state), MANAGER_BASE_URL=f'http://127.0.0.1:{server.server_port}/v1',
               MANAGER_MODEL='fixture', MANAGER_API_KEY='window-test-only', GIT_CONFIG_NOSYSTEM='1', GIT_CONFIG_GLOBAL='/dev/null')

    def run(*cmd, cwd=repo, check=True):
        return sp.run(cmd, cwd=cwd, env=env, check=check, timeout=8, capture_output=True, text=True).stdout

    def outer(*args, check=True):
        return run(tmux, '-S', root/'outer', '-f', '/dev/null', *args, check=check)

    def inner(*args, check=True):
        return run(tmux, '-S', state/'windows.sock', '-f', '/dev/null', *args, check=check)

    def start(*args):
        outer('new-session', '-d', '-x', '130', '-y', '27', '-s', 'user', '-c', repo, '/usr/bin/env', binary, *args)

    def send(*keys):
        outer('send-keys', '-t', 'user', *keys)

    def wait(fn):
        for _ in range(125):
            result = fn()
            if result:
                return result
            time.sleep(.08)
        raise AssertionError((len(server.calls), run(binary, 'windows'), outer('capture-pane', '-p', check=False), inner('capture-pane', '-p', check=False)))

    def view(*markers):
        def seen():
            text = outer('capture-pane', '-p', check=False)
            return text if all(marker in text for marker in markers) else None
        return wait(seen)

    def disconnect(n):
        wait(lambda: len(server.calls) == n)
        window, _, attached = run(binary, 'windows').split()
        assert attached == 'attached'
        assert 'No Manager windows' in run(binary, 'windows', cwd=root)
        assert 'window-test-only' not in inner('show-environment', '-g')
        pid = inner('display-message', '-p', '#{pane_pid}').strip()
        outer('kill-session', '-t', 'user')
        wait(lambda: 'detached' in run(binary, 'windows'))
        server.release.set()
        wait(lambda: len(server.calls) == n+1 and 'Fixture answer '+str(n+1) in inner('capture-pane', '-p'))
        start('attach', window)
        screen = view('Fixture answer '+str(n+1))
        assert inner('display-message', '-p', '#{pane_pid}').strip() == pid
        assert len(server.calls) == n+1
        return screen

    try:
        start()
        view('Start from Git')
        send('b', 'Sidebar test', 'Enter')
        view('Workspace · Sidebar test')
        send('a', 'Reconnect safely', 'Enter')
        view('Reconnect safely')
        send('+')
        view('Live Bash in')
        send('y', 'Enter')
        screen = view('╭ Tasks', '▼ Sidebar test', 'Reconnect safely', 'Live Bash', '/tasks · Untitled', 'here')
        first, = [p.parent.parent for p in (state/'harness').glob('*/*/.work/TASK.md') if p.read_text().startswith('Untitled')]
        send('private-first-turn', 'Enter', 'Enter')
        screen = disconnect(1)
        sid, = [p.parent.name for p in state.rglob('session.json')]
        assert (first/'first-check').exists() and not (repo/'first-check').exists() and 'private-first-turn' in screen
        assert 'Sidebar test' not in json.dumps(server.calls[:2])
        print('PASS: closed mid-turn, first task finished detached, same live process and task')
        rows = screen.splitlines()
        pos = lambda title: next(i for i, line in enumerate(rows) if title in line[:38] and i >= 2)
        diff = pos('Reconnect safely') - pos('Untitled')
        send('C-t', *(['Down' if diff>0 else 'Up']*abs(diff)), 'Enter')
        view('Open Live Bash', 'Reconnect safely')
        send('y')
        assert 'private-first-turn' not in view('/tasks · Reconnect safely')
        send('do-a-workspace-check', 'Enter', 'Enter')
        screen = disconnect(3)
        assert '/tasks · Reconnect safely' in screen
        assert 'private-first-turn' not in json.dumps(server.calls[2:])
        task = next(state.rglob('reconnect-safely/TASK.md')).parent
        assert (task.parents[2]/'task-check').exists() and not (repo/'task-check').exists()
        print('PASS: closed mid-turn in child task, task Bash finished in its own workspace, no duplicated calls')
        send('/tasks', 'Enter')
        view('Workspace · Sidebar test')
        send('Enter')
        view('Open Live Bash')
        send('f')
        screen = view('/tasks · Reconnect safely')
        assert 'do-a-workspace-check' not in screen
        send('fresh-check', 'Enter', 'Enter')
        view('Fixture answer 5')
        fresh = json.dumps(server.calls[-1])
        assert 'do-a-workspace-check' not in fresh and 'private-first-turn' not in fresh
        assert 'prior_window' in fresh and 'task-check' in fresh and 'first-check' not in fresh, fresh[-800:]
        print('PASS: fresh task turn sees the prior change, not the old chat or another workspace')
        send('/quit', 'Enter')
        view('Workspace · Sidebar test')
        send('q')
        screen = view('Fixture answer 2', 'private-first-turn', 'Reconnect safely')
        assert 'Fixture answer 5' not in screen
        send('/quit', 'Enter')
        wait(lambda: 'No Manager windows' in run(binary, 'windows'))
        start('--resume', sid, '--shell')
        view('Fixture answer 2', 'Reconnect safely')
        outer('resize-window', '-x', '52', '-y', '19')
        wait(lambda: 'Ctrl-T  navigate' not in view('Fixture answer 2'))
        send('/tasks', 'Enter')
        view('b blank')
        send('q')
        wait(lambda: 'No Manager windows' in run(binary, 'windows'))
        assert len(server.calls) == 5
        print('PASS: return to original chat, explicit quit releases lock, exact task resume, narrow /tasks')
    finally:
        server.release.set()
        outer('kill-server', check=False)
        inner('kill-server', check=False)


if __name__ == '__main__':
    with http.server.ThreadingHTTPServer(('127.0.0.1', 0), WindowModel) as server:
        server.calls = []
        server.release = threading.Event()
        threading.Thread(target=server.serve_forever, daemon=True).start()
        with tempfile.TemporaryDirectory(prefix='win-', dir='/tmp') as tmp:
            check(Path(tmp).resolve(), Path(sys.argv[1]).resolve(), server)
