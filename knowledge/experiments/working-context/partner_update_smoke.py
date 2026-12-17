"""Offline PTY: pass two different Manager builds, both supporting /update."""
import fcntl
import hashlib
import http.server
import json
import os
from pathlib import Path
import pty
import select
import shutil
import struct
import subprocess
import sys
import tempfile
import termios
import threading
import time

requests = []
release = threading.Event()


class Fixture(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_GET(self):
        self.send_response(200)
        self.end_headers()
        self.wfile.write(b'{"data":[{"id":"fixture","context_window":8192}]}')

    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers['content-length'])))
        requests.append(body)
        self.send_response(200)
        self.send_header('Content-Type', 'text/event-stream')
        self.end_headers()
        if len(requests) == 1:
            release.wait(10)
        self.wfile.write(b'data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"Complete"}}]}\n\n'
                         b'data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}\n\ndata: [DONE]\n\n')


def until(predicate, seconds=5):
    end = time.monotonic() + seconds
    while not predicate():
        if time.monotonic() > end:
            raise AssertionError('timeout')
        time.sleep(.025)


def check(root, url):
    exe = root / 'manager'
    shutil.copy(sys.argv[1], exe)
    exe.chmod(0o755)
    other = root / 'other'
    shutil.copy(sys.argv[2], other)
    other.chmod(0o755)
    digests = [hashlib.sha256(p.read_bytes()).hexdigest()[:12].encode() for p in (exe, other)]
    assert digests[0] != digests[1]
    fd, slave = pty.openpty()
    fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack('HHHH', 28, 102, 0, 0))
    env = dict(HOME=str(root), TERM='xterm-256color', LANG='en_US.UTF-8', PATH='/usr/bin:/bin',
               MANAGER_BASE_URL=url, MANAGER_API_KEY='fixture', MANAGER_MODEL='fixture',
               MANAGER_HOME=str(root / 'state'))
    proc = subprocess.Popen([exe, '--chat-only'], cwd=root, env=env, stdin=slave, stdout=slave,
                            stderr=slave, preexec_fn=lambda: (os.setsid(), fcntl.ioctl(0, termios.TIOCSCTTY, 0)))
    os.close(slave)
    log = b''

    def send(data):
        os.write(fd, data)

    def expect(token):
        nonlocal log
        end = time.monotonic() + 5
        while token not in log and time.monotonic() < end:
            if select.select([fd], [], [], .1)[0]:
                b = os.read(fd, 65536)
                if not b:
                    break
                log += b
        assert token in log, (token, log[-1000:])
        log = log.split(token, 1)[1]

    try:
        expect(b'Tab Center')
        send(b'/update\r')
        expect(b'Already running')
        expect(digests[0])
        send(b'one\r')
        expect(b'Queued')
        time.sleep(1.25)
        send(b'two')
        time.sleep(1.05)
        assert not requests, 'sent during typing'
        send(b'\rthree\r')
        time.sleep(.25)
        assert not requests, 'no pause after Enter'
        until(lambda: len(requests) == 1)
        assert requests[0]['messages'][-1]['content'] == 'one\ntwo\nthree'
        assert not requests[0].get('tools')
        if '--inspect' in sys.argv[3:]:
            send(b'/inspect\r')
            expect(b'Runtime')
            expect(b'F3 hide' if '--dock' in sys.argv[3:] else b'F3/Esc back')
            send(b'q/usage\r')
            expect(b'Usage')
            send(b'q')
            expect(b'Message fixture')
            assert len(requests) == 1, 'inspection called the provider'
        send(b'four\rfive\r')
        time.sleep(.15)
        release.set()
        expect(b'Complete')
        assert len(requests) == 1, 'turn completion split a pending group'
        send(b'\r')
        until(lambda: len(requests) == 2, 1)
        assert requests[1]['messages'][-1]['content'] == 'four\nfive'
        expect(b'Complete')
        time.sleep(.35)
        saves = list(root.glob('state/harness/*/*/session.json'))
        assert len(saves) == 1
        session = saves[0].parent.name.encode()
        os.replace(other, exe)
        send(b'/update\r')
        expect(digests[1])
        expect(b'y restart')
        send(b'n')
        expect(b'Message fixture')
        send(b'/update\r')
        expect(b'y restart')
        send(b'y')
        expect(b'Session ' + session)
        expect(b'Tab Center')
        expect(b'five')
        send(b'/update\r')
        expect(b'Already running')
        expect(digests[1])
        assert len(requests) == 2
        send(b'\x03')
        end = time.monotonic() + 4
        while proc.poll() is None and time.monotonic() < end:
            if select.select([fd], [], [], .05)[0]:
                try:
                    if not os.read(fd, 65536):
                        break
                except OSError:
                    break
        assert proc.wait(timeout=1) == 0
        print('PASS: typing extends pause, one request per group, busy grouping, empty Enter, exact session update, no extra requests')
    finally:
        release.set()
        os.close(fd)
        if proc.poll() is None:
            proc.kill()
            proc.wait()


if __name__ == '__main__':
    with http.server.ThreadingHTTPServer(('127.0.0.1', 0), Fixture) as server, tempfile.TemporaryDirectory() as td:
        threading.Thread(target=server.serve_forever, daemon=True).start()
        check(Path(td), f'http://127.0.0.1:{server.server_port}/v1')
