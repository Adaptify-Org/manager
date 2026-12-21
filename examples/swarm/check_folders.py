"""Private Board, real saved chat locks, two launch folders. No model or live home."""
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
parser.add_argument('--other', type=Path, help='optional second Manager build for the other folder')
parser.add_argument('--legacy', action='store_true', help='expect the second build to lack turn metadata')
args = parser.parse_args()
MANAGER = args.manager.resolve()
OTHER = args.other.resolve() if args.other else MANAGER
EXAMPLE = Path(__file__).resolve().parent
calls = []


class UnexpectedRequest(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        calls.append(self.path)
        self.send_error(404)

    do_POST = do_GET


with tempfile.TemporaryDirectory(dir='/tmp', prefix='folders-') as tmp, \
     http.server.HTTPServer(('127.0.0.1', 0), UnexpectedRequest) as server:
    threading.Thread(target=server.serve_forever, daemon=True).start()
    root = Path(tmp).resolve()
    here, other = root / 'Editor', root / 'Website'
    (here / 'src' / 'ui').mkdir(parents=True)
    other.mkdir()
    (other / 'not-for-editor').touch()
    tmux = shutil.which('tmux')
    env = dict(HOME=str(root), PATH='/usr/bin:/bin', TERM='xterm-256color',
               LANG='en_US.UTF-8', MANAGER_HOME=str(root / 'state'),
               MANAGER_BASE_URL=f'http://127.0.0.1:{server.server_port}/v1',
               MANAGER_MODEL='fixture', MANAGER_API_KEY='fixture-only')

    def run(*cmd, data=None):
        return subprocess.check_output(cmd, cwd=here, env=env, input=data, text=True, timeout=8)

    def mux(*args):
        return run(tmux, '-S', str(root / 's'), '-f', '/dev/null', *args)

    def start(name, directory, binary, mode):
        mux('new-session', '-d', '-x', '130', '-y', '27', '-s', name,
            '-c', str(directory), str(binary), mode)

    def wait(*markers, absent=()):
        for _ in range(100):
            screen = mux('capture-pane', '-t', 'board', '-p')
            assert 'not-for-editor' not in screen
            if all(word in screen for word in markers) and not any(word in screen for word in absent):
                return screen
            time.sleep(.09)
        raise AssertionError((markers, absent, screen))

    def send(*keys):
        mux('send-keys', '-t', 'board', *keys)

    def goals():
        return json.loads(run(*address, 'goals', '--json'))

    run('/usr/bin/git', 'init', '-q', '-b', 'topic')
    source = here / 'src/ui/menu.go'
    source.write_text('first\n')
    run('/usr/bin/git', 'add', 'src/ui/menu.go')
    source.write_text('second\n')
    (here / 'design draft').touch()
    run(MANAGER, '-p', 'fixture', 'compose', 'apply', EXAMPLE / 'compose.yaml')
    address = (MANAGER, '-p', 'fixture', 'board', 'steward', 'work', 'shared')
    run(*address, 'goal', '.', data='Existing outcome\n')
    before = goals()
    run(*address, 'pin')
    try:
        start('editor', here, MANAGER, '--shell')
        start('website', other, OTHER, '--chat-only')
        start('board', here, MANAGER, '--chat-only')
        overview = wait('3 open chats', 'Editor/ · 2 chats here', 'Website/ · 1 chat',
                        'topic · 2 changed', 'Existing outcome', '1 open · 0 claimed')
        print(overview)
        send('/board', 'Enter')
        wait('NORMAL · Board', 'Existing outcome')
        send('F')
        wait('› ▸ src/ · 1 changed', 'Folders · private', absent=('menu.go',))
        send('Enter')
        wait('▾ src/', '▸ ui/ · 1 changed')
        send('Down', 'Enter')
        wait('▾ ui/', 'menu.go · AM')
        send('C')
        wait('Changes · unlinked', 'AM  src/ui/menu.go', '??  design draft')
        (here / 'new file').touch()
        wait('3 changed', 'new file')
        send('A')
        screen = wait('Activity · private', '/Website', 'This chat', 'Jobs · this Manager')
        print(screen)
        if args.legacy:
            assert 'turn unknown' in screen
        else:
            assert 'turn unknown' not in screen
        # Closing the outer window only detaches. Explicitly exit this chat.
        mux('send-keys', '-t', 'editor', '/quit', 'Enter')
        send('Escape')
        wait('2 open chats', 'Editor/ · 1 chat here', 'Website/ · 1 chat', 'Existing outcome')
        mux('resize-window', '-t', 'board', '-x', '57', '-y', '20')
        wait('F tree', 'Existing outcome')
        send('C')
        wait('Changes · unlinked', 'new file')
        send('Escape')
        wait('Existing outcome')
        assert goals() == before and not calls, calls
        print('PASS: two scopes here, one elsewhere, tree, changes, activity, close, narrow layout; unchanged goal, no requests')
    finally:
        server.shutdown()
        # A detached Manager owns its own server. Either may have already exited.
        for socket in (root / 's', root / 'state' / 'windows.sock'):
            subprocess.run([tmux, '-S', str(socket), 'kill-server'], env=env, capture_output=True, timeout=5)
