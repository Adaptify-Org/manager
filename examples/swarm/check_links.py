"""A real terminal, local shell tests and two private chats. Loopback only."""
import argparse
import http.server
import json
from pathlib import Path
import shutil
import subprocess
import tempfile
import threading
import time

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument('manager', type=Path)
MANAGER = parser.parse_args().manager.resolve()
EXAMPLE = Path(__file__).resolve().parent
calls = []


class LocalModel(http.server.BaseHTTPRequestHandler):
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
        assert self.headers['Authorization'] == 'Bearer fixture-only'
        data = self.rfile.read(int(self.headers['content-length'])).decode()
        n = len(calls)
        calls.append(data)
        scripts = ['python3 -m unittest test_menu',
                   'printf "ready = True\\n" > menu.py',
                   'python3 -m unittest test_menu', None, None,
                   'echo unrelated > separate.txt', None]
        # Exercise the actual subprocess status, including a failed test.
        assert n < len(scripts), n
        if scripts[n]:
            args = dict(command=scripts[n], timeout_s=10, description='Check the fixture privately')
            fn = {'name': 'bash', 'arguments': json.dumps(args)}
            delta = {'tool_calls': [{'id': f'call-{n}', 'index': 0, 'type': 'function', 'function': fn}]}
        else:
            delta = {'content': f'fixture-answer-{n}'}
        finish = 'tool_calls' if scripts[n] else 'stop'
        event = {'choices': [{'index': 0, 'delta': delta, 'finish_reason': finish}]}
        self.reply('data: ' + json.dumps(event) + '\n\ndata: [DONE]\n\n', 'text/event-stream')


with tempfile.TemporaryDirectory(dir='/tmp', prefix='links-') as tmp, \
     http.server.HTTPServer(('127.0.0.1', 0), LocalModel) as server:
    threading.Thread(target=server.serve_forever, daemon=True).start()
    root = Path(tmp).resolve()
    here = root / 'Editor'
    here.mkdir()
    state = root / 'state'
    tmux = shutil.which('tmux')
    env = dict(HOME=str(root), PATH='/usr/bin:/bin', TERM='xterm-256color',
               LANG='en_US.UTF-8', MANAGER_HOME=str(state),
               MANAGER_BASE_URL=f'http://127.0.0.1:{server.server_port}/v1',
               MANAGER_MODEL='fixture', MANAGER_API_KEY='fixture-only')

    def run(*cmd, data=None):
        return subprocess.check_output(cmd, cwd=here, env=env, input=data, text=True, timeout=12)

    def mux(*args):
        return run(tmux, '-S', str(root / 's'), '-f', '/dev/null', *args)

    def start(name, *extra):
        mux('new-session', '-d', '-x', '158', '-y', '36', '-s', name,
            '-c', str(here), str(MANAGER), '--shell', '--provider', 'openai-chat', *extra)

    def wait(*markers, absent=(), target='board'):
        for _ in range(125):
            screen = mux('capture-pane', '-t', target, '-p')
            if all(word in screen for word in markers) and not any(word in screen for word in absent):
                return screen
            time.sleep(.08)
        raise AssertionError((markers, absent, len(calls), screen))

    def send(*keys, target='board'):
        mux('send-keys', '-t', target, *keys)

    def goals():
        return json.loads(run(*address, 'goals', '--json'))

    log = state / 'harness/work-links.json'

    def entries():
        return json.loads(log.read_text())['Entries']

    run('/usr/bin/git', 'init', '-q', '-b', 'topic')
    (here / 'menu.py').write_text('ready = False\n')
    (here / 'test_menu.py').write_text('import unittest, menu\nclass TestMenu(unittest.TestCase):\n'
                                      '    def test_ready(self): self.assertTrue(menu.ready)\n')
    (here / '.gitignore').write_text('__pycache__/\n')
    run('/usr/bin/git', 'add', '.')
    run(MANAGER, '-p', 'fixture', 'compose', 'apply', EXAMPLE / 'compose.yaml')
    address = (MANAGER, '-p', 'fixture', 'board', 'steward', 'work', 'shared')
    run(*address, 'goal', '.', data='Task-first Manager experience\n')
    run(*address, 'goal', '.', data='Unrelated task\n')
    before = goals()
    run(*address, 'pin')
    try:
        start('board')
        start('other')
        wait('Browse chats', 'Task-first Manager experience', '2 open chats')
        send('/board', 'Enter')
        wait('NORMAL · Board')
        send('Enter')
        wait('Board / #', 't turn')
        send('t', 'private-check-123', 'Enter')
        wait('Review private turn', 'y send turn')
        assert not calls and not log.exists()
        send('y')
        wait('fixture-answer-3', 'WRITE · Chat')
        e = entries()[0]
        goal = '#' + e['Work']['Goal']
        assert len(calls) == 4 and goal + ' r1' in calls[0] and 'Unrelated task' not in calls[0]
        assert e['Attempt'] == 'returned' and e['Turn'] == e['Intent'] == 1
        assert [x.get('Exit', 0) for x in e['Results']] == [1, 0, 0], e
        assert all(x['At'] and x['Status'] == 'exit' for x in e['Results'])
        assert 'FAILED' in calls[1] and 'exit=1' in calls[1] and 'exit=0' in calls[3]
        send('different conversation', 'Enter', 'Enter')
        wait('fixture-answer-4')
        wait('WRITE · Chat', target='other')
        send('separate work', 'Enter', 'Enter', target='other')
        wait('fixture-answer-6', target='other')
        assert len(entries()) == 1 and (here / 'separate.txt').exists()
        send('/board', 'Enter')
        wait('NORMAL · Board', 'This chat')
        send('Enter', 'C')
        wait('Link to ' + goal, 'menu.py', 'separate.txt')
        send('g', 'Down', 'Down', 'Down')
        wait('› AM  menu.py')
        send('L')
        wait('Review private link', 'menu.py')
        send('y')
        print(wait('linked AM menu.py', 'exit 0', 'not verified', absent=('separate.txt',)))
        assert len(entries()) == 2 and entries()[1]['Path'] == 'menu.py'
        send('E', 'Right')
        wait('Private 2/2', 'exit 1', 'exit 0', 'step 3')
        send('Escape')
        wait('Board / #')
        send('Escape')
        wait('F tree')
        send('C')
        wait('↳ ' + goal)
        send('g', 'Down', 'Down', 'Down', 'Down', 'Enter')
        wait('Board / ' + goal)
        send('Escape')
        wait('F tree')
        send('S')
        wait('Chats · private', 'Task 1/1')
        send('Enter')
        wait('Board / ' + goal)
        send('Escape')
        wait('F tree')
        send('A')
        wait('Turn 2 · unassigned', 'Turn 1')
        send('G', 'Up', 'Up')
        wait('›   Turn 2 · unassigned')
        send('L')
        wait('Link to which task?')
        send('Down', 'Enter')
        wait('Review private link', 'Unrelated task', 'turn 2')
        send('y')
        wait('linked · turn 2')
        assert len(entries()) == 3 and entries()[2]['Work'] != e['Work']
        send('Escape')
        wait('F tree')
        send('S')
        wait('Task 1/2', '2 linked tasks')
        send('Right')
        wait('Task 2/2', 'Unrelated task')
        send('Enter')
        wait('linked · turn 2')
        send('E', 'u')
        wait('y unlink')
        send('y')
        wait('Unlinked · source unchanged')
        assert len(entries()) == 2
        print('PASS: associate an older turn to a different task and undo it')
        print('PASS: real failed and passing tests, links via changes, chat and task; unrelated edit and ordinary turn unassigned')
        # Bookmark the first goal from the second window. Its separate
        # shell command and file must NOT become part of this task.
        send('/board', 'Enter', target='other')
        wait('NORMAL · Board', target='other')
        send('Enter', 'l', target='other')
        wait('Review private bookmark', target='other')
        send('y', target='other')
        wait('Linked to this chat', 'exit 0', target='other', absent=('separate.txt',))
        send('Escape', target='other')
        print(wait('Private · 2 chats · 1 file', 'exit 0', target='other'))
        assert len(entries()) == 3 and not entries()[2].get('Results')
        send('Enter', 'E', target='other')
        wait('Chat bookmark', target='other')
        send('u', 'y', target='other')
        wait('Unlinked · source unchanged', target='other')
        send('Escape', target='other')
        wait('Private · 1 chat · 1 file', target='other')
        send('Escape', target='other')
        wait('WRITE · Chat', target='other')
        print('PASS: two chats on one outcome; one conversation on two tasks; no implicit attribution')
        # Close only the contributing Manager. Browse the remaining chat
        # without reading the first conversation, then resume by locked ID.
        # Leave the detail view before issuing a chat command. Closing the
        # outside terminal would only detach and leave the chat locked.
        for _ in range(6):
            if 'WRITE · Chat' in mux('capture-pane', '-t', 'board', '-p').splitlines()[0]:
                break
            send('Escape')
            time.sleep(.2)
        wait('WRITE · Chat', target='board')
        send('/quit', 'Enter')
        wait('Recent · here', '1 open chat', target='other')
        send('/chats', 'Enter', target='other')
        wait('Chats · private', e['Session'][:8], target='other', absent=('private-check-123',))
        send('Down', target='other')
        wait('Task 1/1', 'Task-first Manager experience', target='other')
        send('Enter', target='other')
        wait('Board / ' + goal, 'linked AM menu.py', 'exit 0', target='other')
        send('r', target='other')
        wait('private-check-123', 'fixture-answer-3', 'WRITE · Chat', target='other')
        # A fresh UI can reopen the exact source, then the task by chat.
        mux('new-session', '-d', '-x', '80', '-y', '24', '-s', 'keep', 'sleep', '90')
        send('/quit', 'Enter', target='other')
        time.sleep(.4)
        start('board', '--resume', e['Session'])
        wait('WRITE · Chat', 'fixture-answer-3')
        mux('resize-window', '-t', 'board', '-x', '65', '-y', '27')
        send('/chats', 'Enter')
        wait('Chats · private', 'Task 1/1', absent=('Browse chats',))
        send('Enter')
        wait('Board / ' + goal, 'linked AM menu.py', 'exit 0')
        send('E', 'u')
        wait('y unlink')
        send('y')
        wait('Unlinked · source unchanged', 'exit 0', absent=('menu.py',))
        assert len(entries()) == 1 and (here / 'menu.py').exists()
        print('PASS: locked session resume, restart, narrow navigation, unlink keeps the file and test')
        assert goals() == before and len(calls) == 7
        assert not any(t in log.read_text() for t in ['private-check-123', 'test_menu', 'separate.txt', 'fixture-answer', 'Check the fixture'])
    finally:
        server.shutdown()
        # A detached Manager owns its own server. Either may have already exited.
        for socket in (root / 's', root / 'state' / 'windows.sock'):
            subprocess.run([tmux, '-S', str(socket), 'kill-server'], env=env, capture_output=True, timeout=5)
