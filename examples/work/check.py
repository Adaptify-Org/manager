"""Exercise task workspaces with a private tmux socket and a local scripted model."""
import http.server
import json
from pathlib import Path
import os
import shutil
import subprocess as sp
import sys
import tempfile
import threading
import time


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
        assert self.path == '/v1/chat/completions'
        assert self.headers['Authorization'] == 'Bearer test-only'
        data = self.rfile.read(int(self.headers['content-length'])).decode()
        request = json.loads(data)
        calls = self.server.calls
        calls.append(request)
        delta = {'content': 'Fixture response ' + str(len(calls))}
        if len(calls) == 1:
            script = '''set -e
printf private-desk > "$MANAGER_DESK"
test "$(cat note)" = clean
printf from-child > note
child="$(dirname "$MANAGER_TASK")/tasks/key-test"
mkdir -p "$child"
printf 'Verify shortcuts\\nNeeds decision: Keep Ctrl-T?' > "$child/TASK.md"
printf evidence > "$child/results.md"'''
            fn = {'name': 'bash', 'arguments': json.dumps({'command': script, 'description': 'Add a nested test task'})}
            delta = {'tool_calls': [{'id': 'tool-1', 'index': 0, 'type': 'function', 'function': fn}]}
        event = {'choices': [{'index': 0, 'delta': delta, 'finish_reason': 'tool_calls' if 'tool_calls' in delta else 'stop'}]}
        self.reply('data: ' + json.dumps(event) + '\n\ndata: [DONE]\n\n', 'text/event-stream')


def check(root, binary, server):
    home = root / 'state'
    repo = root / 'source'
    repo.mkdir()
    env = dict(PATH='/usr/bin:/bin', HOME=str(root), TERM='xterm-256color', LANG='en_US.UTF-8', SHELL='/bin/sh',
               MANAGER_HOME=str(home), MANAGER_BASE_URL=f'http://127.0.0.1:{server.server_port}/v1',
               MANAGER_API_KEY='test-only', MANAGER_MODEL='fixture', GIT_CONFIG_NOSYSTEM='1', GIT_CONFIG_GLOBAL='/dev/null')

    def git(*args):
        sp.run(['/usr/bin/git', *args], cwd=repo, env=env, timeout=6, check=True, capture_output=True)

    git('init', '--template=', '-b', 'main')
    (repo/'note').write_text('clean')
    git('add', 'note')
    git('-c', 'user.name=Fixture', '-c', 'user.email=test@localhost', 'commit', '-m', 'base')
    (repo/'note').write_text('unrelated')
    tmux = shutil.which('tmux')
    assert tmux and binary.is_file()

    def tm(*args, check=True):
        return sp.run([tmux, '-S', root/'sock', '-f', '/dev/null', *args], cwd=repo, env=env, timeout=6,
                      capture_output=True, check=check, text=True).stdout

    def wait(text):
        deadline = time.monotonic() + 10
        while time.monotonic() < deadline:
            view = tm('capture-pane', '-p')
            if text in view:
                return view
            time.sleep(.08)
        raise AssertionError((text, len(server.calls), view))

    def send(keys, expect=''):
        tm('send-keys', *keys)
        if expect:
            return wait(expect)

    def save(name, view):
        if os.environ.get('WORK_CAPTURE'):
            (Path(os.environ['WORK_CAPTURE']) / (name+'.txt')).write_text(view)
        print(name + ':', ' / '.join(x.strip() for x in view.splitlines() if x.strip())[:330])

    try:
        help_text = sp.run([binary], cwd=repo, env=env, stdin=sp.DEVNULL, capture_output=True,
                           text=True, timeout=6, check=True).stdout
        assert 'personal task tree' in help_text and not home.exists()
        tm('new-session', '-d', '-x', '106', '-y', '27', '-s', 'work', '-c', repo, '/usr/bin/env', binary)
        save('Default', wait('Start from Git'))
        send(['n', 'Navigation', 'Enter'], 'Workspace · Navigation')
        save('Child', send(['a', 'Small screens', 'Enter'], 'Small screens'))
        time.sleep(.2)
        wait('Workspace · Navigation')
        send(['Enter'], 'Open Live Bash')
        save('Partner', send(['y'], '/tasks · Small screens'))
        assert not server.calls
        save('Execution', send(['private-message', 'Enter', 'Enter'], 'Fixture response 2'))
        tree = wait('Verify shortcuts')
        save('Live',tree)
        assert '▼ Navigation' in tree and '▼ Small screens' in tree and '└── ? Verify shortcuts' in tree,tree
        send(['C-t', 'Left'], '▶ ? Small screens')
        send(['Right', 'Down'], '? Keep Ctrl-T?')
        send(['Escape'], 'Ctrl-T  navigate')
        assert len(server.calls) == 2
        assert 'Navigation' in json.dumps(server.calls[0])
        assert 'Small screens' in json.dumps(server.calls[0])
        send(['/goldfish', 'Enter'], 'Only this TASK.md')
        save('Review', send(['Fresh eyes?', 'Enter'], 'y send'))
        assert len(server.calls) == 2
        send(['y'], 'Fixture response 3')
        review = server.calls[-1]
        assert len(review['messages']) == 2 and not review.get('tools')
        body = json.dumps(review)
        assert 'Small screens' in body and 'Fresh eyes?' in body
        assert not any(x in body for x in ['private-message', 'Navigation', 'Verify shortcuts', 'private-desk'])
        send(['s'], '/tasks · Small screens')
        save('Return', send(['/tasks', 'Enter'], 'Workspace · Navigation'))
        first = next(home.rglob('small-screens/TASK.md')).parent
        assert len(list(first.glob('goldfish-*.md'))) == 1
        assert (first.parents[2]/'note').read_text() == 'from-child'
        assert (repo/'note').read_text() == 'unrelated'
        send(['Enter','y'], 'private-message')
        send(['C-t', 'Down', 'Enter'], 'Open Live Bash')
        second = send(['y'], '/tasks · Verify shortcuts')
        assert 'private-message' not in second
        assert len(server.calls) == 3
        send(['C-t','Up','Enter'],'Open Live Bash')
        send(['y'], 'private-message')
        send(['/tasks', 'Enter'], 'Workspace · Navigation')
        tm('resize-window', '-x', '44', '-y', '16')
        save('Narrow', wait('b blank'))
        send(['p'], 'Detach this task')
        send(['h'], 'Detached')
        assert not first.exists()
        moved = next(home.rglob('goldfish-*.md')).parent
        assert (moved.parent/'note').read_text() == 'clean'
        assert (moved/'tasks/key-test/results.md').read_text() == 'evidence'
        send(['c'], 'What should survive')
        send(['k','See results.md','Enter'], 'Closed')
        assert len(list(moved.glob('takeaway-*.md'))) == 1
        send(['b', 'Separate project', 'Enter'], 'Workspace · Separate')
        assert len(server.calls) == 3
        assert not (repo/'.work').exists()
        tm('send-keys','q')
        print('PASS: independent workspace, child shell, fresh review, resume, detach, close and blank root')
    finally:
        tm('kill-server', check=False)


if __name__ == '__main__':
    with http.server.ThreadingHTTPServer(('127.0.0.1', 0), Model) as server:
        server.calls = []
        threading.Thread(target=server.serve_forever, daemon=True).start()
        with tempfile.TemporaryDirectory(prefix='mw-', dir='/tmp') as tmp:
            check(Path(tmp).resolve(), Path(sys.argv[1]).resolve(), server)
