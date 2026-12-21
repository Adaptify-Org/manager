"""Offline Manager ChatGPT login → Responses → refresh → logout. Run from repo root.

Only a temporary test build can use this issuer. No browser, real credentials or
production binaries are used. The production guard is tested in internal/direct.
"""
import base64
import hashlib
import http.server
import json
import pathlib
import subprocess
import tempfile
import threading
import urllib.parse
import urllib.request

MODEL = 'gpt-6.3-astra'
REQUESTS = []


def b64(data):
    return base64.urlsafe_b64encode(data).rstrip(b'=').decode()


class Provider(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def reply(self, body, status=200):
        self.send_response(status)
        self.send_header('Content-Type', 'application/json')
        self.end_headers()
        self.wfile.write(json.dumps(body).encode())

    def do_GET(self):
        if self.path == '/.well-known/openid-configuration':
            return self.reply({'revocation_endpoint': origin + '/revoke'})
        assert self.path == '/v1/models'
        assert self.headers['Authorization'] in ['Bearer fake-one', 'Bearer fake-two']
        self.reply({'models': [{'slug': MODEL, 'context_window': 272000},
                               {'slug': 'hidden', 'visibility': 'hide'}]})

    def do_POST(self):
        body = self.rfile.read(int(self.headers['Content-Length']))
        if self.path == '/v1/responses':
            q = json.loads(body)
            assert q['model'] == MODEL and q['reasoning']['effort'] == 'high'
            assert q['stream'] and not q['store']
            REQUESTS.append(self.headers['Authorization'])
            if len(REQUESTS) == 2:
                return self.reply({'error': {'message': 'expired'}}, 401)
            if len(REQUESTS) == 3:
                assert 'first question' in str(q['input'])
            return self.reply({'id': 'response', 'model': MODEL, 'status': 'completed',
                               'output': [{'type': 'message', 'role': 'assistant', 'content': [
                                   {'type': 'output_text', 'text': 'fixture answer'}]}],
                               'usage': {'input_tokens': 100, 'output_tokens': 12}})
        form = urllib.parse.parse_qs(body.decode())
        assert form['client_id'] == ['test-client']
        if self.path == '/revoke':
            assert form['token'] == ['private-two']
            return self.reply({})
        assert self.path == '/api/accounts/oauth/token'
        assert form['resource'] == [origin + '/v1']
        if form['grant_type'] == ['refresh_token']:
            assert form['refresh_token'] == ['private-one']
            return self.reply({'access_token': 'fake-two', 'refresh_token': 'private-two', 'expires_in': 3600})
        assert form['code'] == ['test-code']
        assert b64(hashlib.sha256(form['code_verifier'][0].encode()).digest()) == query['code_challenge'][0]
        claims = {'iss': origin, 'sub': 'test-subject', 'aud': 'test-client',
                  'nonce': query['nonce'][0], 'exp': 4102444800}
        self.reply({'access_token': 'fake-one', 'refresh_token': 'private-one', 'expires_in': 3600,
                    'scope': 'chatgpt.tokens.use.direct', 'id_token': 'e30.' + b64(json.dumps(claims).encode()) + '.x'})


with tempfile.TemporaryDirectory() as tmp, http.server.ThreadingHTTPServer(('127.0.0.1', 0), Provider) as server:
    origin = f'http://127.0.0.1:{server.server_port}'
    threading.Thread(target=server.serve_forever, daemon=True).start()
    root = pathlib.Path(tmp)
    files = {}
    for i, name in enumerate(['plan.go', 'internal/auth/auth.go', 'internal/loop/host.go', 'internal/auth/login.go']):
        path = pathlib.Path('third_party/gohand', name).resolve()
        source = path.read_text().replace('https://auth.openai.com', origin).replace('https://api.openai.com/v1', origin + '/v1')
        source = source.replace('openSystemBrowser(u)', '/* fixture: no browser */')
        target = root / f'overlay{i}.go'
        target.write_text(source)
        files[str(path)] = str(target)
    overlay = root / 'overlay.json'
    overlay.write_text(json.dumps({'Replace': files}))
    exe = root / 'manager'
    subprocess.run(['go', 'build', '-mod=readonly', '-overlay', overlay, '-o', exe, './cmd/manager'], check=True)
    cmd = [exe, 'harness']
    opts = dict(cwd=root, env={'HOME': tmp, 'PATH': '/usr/bin:/bin', 'MANAGER_HOME': str(root/'state')},
                stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)

    def call(*args):
        r = subprocess.run(cmd + list(args), timeout=12, **opts)
        assert r.returncode == 0, r.stderr
        return r.stdout.strip()

    login = subprocess.Popen(cmd + ['login'], **opts)
    try:
        for _ in range(3):
            url = login.stdout.readline().strip()
            if url.startswith(origin + '/'):
                break
        assert url.startswith(origin + '/')
        query = urllib.parse.parse_qs(urllib.parse.urlparse(url).query)
        assert query['agent_name_hint'] == ['Manager']
        assert query['code_challenge_method'] == ['S256']
        callback = query['redirect_uri'][0]
        assert callback.startswith('http://127.0.0.1:')
        data = urllib.parse.urlencode({'state': query['state'][0], 'code': 'test-code', 'client_id': 'test-client'})
        with urllib.request.urlopen(callback + '?' + data, timeout=5) as r:
            assert b'Manager' in r.read()
        out, err = login.communicate(timeout=10)
        assert login.returncode == 0, err
    finally:
        if login.poll() is None:
            login.kill()
            login.wait()
    assert call('models', '--chatgpt') == MODEL
    assert call('--chatgpt', '--trace', '-p', 'first question') == 'fixture answer'
    assert call('--chatgpt', '--trace', '-c', '-p', 'next') == 'fixture answer'
    assert REQUESTS == ['Bearer fake-one', 'Bearer fake-one', 'Bearer fake-two']
    state = next((root/'state').rglob('session.json'))
    assert json.loads(state.read_text())['Transcript']['Last']['Window'] == 272000
    for path in state.parent.glob('*.json'):
        assert not any(word in path.read_text() for word in ('fake-one', 'fake-two', 'private-one', 'private-two', 'test-subject'))
    assert 'Signed out' in call('logout')
    assert 'not signed in' in call('status')
    server.shutdown()
    print('Passed: PKCE, model list, Astra/high, 401 refresh, resume, context size, trace privacy, logout')
