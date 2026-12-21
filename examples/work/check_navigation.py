"""Start, switch and return to work without assigning a chat. Only a scripted loopback provider is used."""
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


class NavigationModel(Model):
    def do_POST(self):
        assert self.headers['Authorization'] == 'Bearer window-test-only'
        request = json.loads(self.rfile.read(int(self.headers['content-length'])))
        self.server.calls.append(request)
        n = len(self.server.calls)
        delta = {'content': 'Fixture answer ' + str(n)}
        if n == 4:
            assert self.server.after_focus.wait(timeout=25)
        if n in (1, 3, 5):
            # Keep the turn live while the test changes the foreground task.
            if n != 5:
                assert self.server.release.wait(timeout=20)
            self.server.release.clear()
            script = 'test -f "$MANAGER_TASK" && { pwd -P; echo "$MANAGER_TASK"; head -1 "$MANAGER_TASK"; } > task-check'
            if n == 3:
                script += '; echo navigation > "$MANAGER_FOCUS"'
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

    def click(x, y):
        # SGR mouse input reaches the real tmux client and terminal decoder.
        outer('send-keys', '-l', '-t', 'user', f'\x1b[<0;{x};{y}M\x1b[<0;{x};{y}m')

    def active():
        return inner('display-message', '-p', '#{pane_id}').strip()

    def capture(name, screen):
        if os.environ.get('WORK_CAPTURE'):
            (Path(os.environ['WORK_CAPTURE']) / (name+'.txt')).write_text(screen)

    def close(*keys):
        send(*keys)
        wait(lambda: 'user:' not in outer('list-sessions', check=False))

    def entries():
        return {p.read_text().splitlines()[0]:p.parent.parent for p in (state/'harness').glob('*/*/.work/TASK.md')}

    def verify_task(title):
        cwd = entries()[title]
        assert (cwd/'task-check').read_text().splitlines() == [str(cwd), str(cwd/'.work/TASK.md'), title]
        assert (cwd/'source').read_text() == 'committed' and not (cwd/'dirty').exists()
        assert not (repo/'task-check').exists()

    def row(title):
        return next(i+1 for i,line in enumerate(view(title).splitlines()) if line.startswith(('│ • '+title, '│ ▼ '+title)))

    try:
        run('/usr/bin/git', 'init', '-q')
        (repo/'source').write_text('committed')
        run('/usr/bin/git', 'add', 'source')
        run('/usr/bin/git', '-c', 'user.name=Fixture', '-c', 'user.email=test@example.com', 'commit', '-qm', 'sample')
        (repo/'source').write_text('not committed')
        (repo/'dirty').write_text('private')
        # Default terminal, no existing rows. No naming, assignment or migration.
        start()
        view('New conversation')
        send('Enter')
        view('Live Bash in')
        send('y', 'Enter')
        screen = view('╭ Tasks', '/tasks · Untitled', 'here', 'Agent', 'Live Bash')
        capture('First', screen)
        first, = entries()
        assert first in screen and 'bind' not in screen.lower() and not server.calls
        one = active()
        send('first-prompt', 'Enter', 'Enter')
        wait(lambda: len(server.calls) == 1)
        wait(lambda: any(p.read_bytes().startswith(b'1') for p in state.rglob('*.worker')))
        worker, = state.rglob('*.worker')
        record = json.loads(worker.read_bytes()[1:])
        assert record['ID'] == entries()[first].name and record['Model'] == 'fixture' and record['Window'].endswith(one)
        assert first in json.dumps(server.calls[0], ensure_ascii=False) and 'task_context' in json.dumps(server.calls[0])
        server.release.set()
        view('Fixture answer 2')
        verify_task(first)
        sid, = [p.parent.name for p in state.rglob('session.json')]
        print('PASS: default first message has a real root, task file, worker, isolated HEAD, matching sidebar and Bash')
        send('/tasks', 'Enter')
        view('Workspace · '+first, 'No agent open')
        send('n', 'Island blue', 'Enter')
        view('Workspace · Island blue')
        close('q')
        # The link is a shortcut, not a second task or inferred relationship.
        first_root, other = entries()[first], entries()['Island blue']
        child = first_root/'.work/tasks/navigation'
        child.mkdir(parents=True, mode=0o700)
        (child/'TASK.md').write_text('Find related work')
        brief = first_root/'.work/TASK.md'
        link = '[misleading](../../'+other.name+'/.work/TASK.md)'
        brief.write_text(first+'\n\n'+link+'\n[missing](../../'+'Z'*26+'/.work/TASK.md)')
        start('--resume', sid, '--shell')
        screen = view('/tasks · '+first, 'Fixture answer 2', 'Island blue', 'here')
        assert len(entries()) == 2 and 'first-prompt' in screen
        one = active()
        send('still-working', 'Enter', 'Enter')
        wait(lambda: len(server.calls) == 3)
        server.release.set()
        screen = view('busy · here', 'by parent', 'Working on: Find related work', '↗ Island blue', '↗ Unavailable task')
        capture('Working', screen)
        assert len(list(state.rglob('*.worker'))) == 1 and len(list(state.rglob('session.json'))) == 1
        info = json.loads(next(state.rglob('*.worker')).read_bytes()[1:])
        assert info['ID'] == first_root.name and info['Focus'] == info['ID']+'/tasks/navigation'
        assert len(server.calls) == 4 and active() == one
        print('PASS: parent declares a child while busy, no second session or child worker')
        send('C-t', 'Down')
        capture('Parent',view('By parent · fixture', 'From: '+first))
        send('Down', 'Down', 'Enter')
        view('Linked task unavailable')
        assert active()==one
        send('Up')
        view('Linked task · separate root', 'Enter reveal')
        send('Enter')
        capture('Shortcut',view('← Back','Workspace · Island blue','Task preview'))
        send('BSpace')
        view('Current task', 'Working on: Find related work')
        shortcut = next(i+1 for i,line in enumerate(screen.splitlines()) if '↗ Island blue' in line[:52])
        click(12, shortcut)
        view('← Back', 'Workspace · Island blue')
        assert active()==one and len(list(state.rglob('session.json'))) == 1 and len(server.calls)==4
        send('Enter')
        review = view('Open Live Bash', 'y open')
        assert 'bind' not in review.lower()
        click(review.splitlines()[-2].index('y open') + 1, len(review.splitlines()) - 1)
        screen = view('/tasks · Island blue', 'busy', 'Agent', 'Back')
        two = active()
        assert one != two and 'first-prompt' not in screen
        capture('Switch', screen)
        dist = row(first) - row('Island blue')
        send('draft-only', 'C-t', *(['Down' if dist > 0 else 'Up']*abs(dist)))
        capture('Worker', view('Working · fixture', 'Task preview', 'Working on: Find related work'))
        send('Enter')
        view('/tasks · '+first, 'still-working', 'Ctrl-T  navigate')
        assert active() == one and len(server.calls) == 4
        server.after_focus.set()
        view('Fixture answer 4')
        idle = wait(lambda: (text if 'by parent' not in (text := outer('capture-pane','-p')) and 'Working on:' not in text and 'busy · here' not in text else None))
        capture('Idle', idle)
        assert 'Find related work' in idle and 'here' in idle
        print('PASS: keyboard and mouse shortcuts, missing target, normal access review, same pane and no stale activity')
        click(12, shortcut)
        view('← Back', 'Workspace · Island blue')
        send('Enter')
        view('draft-only', '/tasks · Island blue')
        assert active() == two
        send(*['BSpace'] * len('draft-only'))
        send('second-prompt', 'Enter', 'Enter')
        view('Fixture answer 6')
        verify_task('Island blue')
        assert 'first-prompt' not in json.dumps(server.calls[4:])
        assert 'second-prompt' not in json.dumps(server.calls[:4])
        assert 'draft-only' not in json.dumps(server.calls)
        print('PASS: independent work stays alive, returning restores the same panes, draft and histories, no routing calls')
        click(7, 2)
        view('/tasks · '+first, 'Fixture answer 4')
        assert active() == one
        click(8, row('Island blue'))
        view('/tasks · Island blue')
        send('/quit', 'Enter')
        view('Workspace · Island blue')
        send('q')
        view('Fixture answer 4')
        close('/quit', 'Enter')
        start()
        screen = view('Workspace · ', first, 'Island blue')
        click(8, row(first))
        view('Open Live Bash')
        send('y')
        screen = view('/tasks · '+first, 'here', 'first-prompt', 'Fixture answer 4')
        capture('Reopen', screen)
        assert len(server.calls) == 6 and len(entries()) == 2
        assert 'second-prompt' not in screen
        send('/fork', 'Enter')
        view('Session ', 'Fixture answer 4', 'here')
        wait(lambda: len(list(state.rglob('session.json'))) == 3)
        assert len(entries()) == 2
        send('/tasks', 'Enter')
        view('Workspace · '+first)
        send('Enter', 'f')
        screen = view('/tasks · '+first, 'What are we working on?')
        assert 'first-prompt' not in screen and len(entries()) == 2
        send('/quit', 'Enter')
        view('Workspace · '+first)
        close('q')
        print('PASS: task selection after exit resumes its latest chat; fork and fresh stay within that task')
        start('--chat-only')
        screen = view('Chat only', '/tasks · Untitled', 'here', 'Agent')
        third, = set(entries()) - {first, 'Island blue'}
        assert third in screen and not (entries()[third]/'source').exists()
        send('private-no-bash', 'Enter', 'Enter')
        view('Fixture answer 7')
        request = json.dumps(server.calls[6])
        assert 'task_context' not in request and '"bash"' not in request and 'first-prompt' not in request
        close('/quit', 'Enter')
        start('tasks')
        view('Workspace · ', third)
        click(8, row(third))
        view('Open chat only')
        send('y')
        screen = view('Chat only', 'private-no-bash', 'Fixture answer 7', 'here')
        assert 'Live Bash' not in screen and len(server.calls) == 7
        print('PASS: chat-only returns through the same tree with no shell or file context')
    finally:
        server.after_focus.set()
        server.release.set()
        outer('kill-server', check=False)
        inner('kill-server', check=False)


if __name__ == '__main__':
    with http.server.ThreadingHTTPServer(('127.0.0.1', 0), NavigationModel) as server:
        server.calls = []
        server.release = threading.Event()
        server.after_focus = threading.Event()
        threading.Thread(target=server.serve_forever, daemon=True).start()
        with tempfile.TemporaryDirectory(prefix='win-', dir='/tmp') as tmp:
            check(Path(tmp).resolve(), Path(sys.argv[1]).resolve(), server)
