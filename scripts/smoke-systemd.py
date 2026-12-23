"""Exercise the installed service locally; no real user data or Minecraft."""
import json
import pathlib
import secrets
import sys
import urllib.error
import urllib.request

mode, directory = sys.argv[1:]
state = pathlib.Path(directory)
base = 'http://127.0.0.1:8080'
origin = 'https://panel.example.test'
cookie_file = state / 'cookie'
cookie = cookie_file.read_text() if cookie_file.exists() else None


def request(path, expected, payload=None, authenticated=True):
    headers = {'Accept': 'application/json'}
    if authenticated and cookie:
        headers['Cookie'] = cookie
    data = None
    if payload is not None:
        data = json.dumps(payload).encode()
        headers.update({'Content-Type': 'application/json', 'Origin': origin, 'X-Chunkd-Request': '1'})
    req = urllib.request.Request(base + path, data=data, headers=headers)
    try:
        response = urllib.request.urlopen(req, timeout=5)
    except urllib.error.HTTPError as error:
        response = error
    with response:
        assert response.code == expected, (path, response.code, expected)
        return response.read(), response.headers


if mode == 'setup':
    assert b'/assets/' in request('/', 200)[0]
    request('/odata/Servers', 401, authenticated=False)
    session = json.loads(request('/odata/GetSession()', 200)[0])['value']
    assert session['SetupRequired']
    credentials = {'Username': 'disposable-admin', 'Password': secrets.token_urlsafe(24)}
    token = pathlib.Path('/var/lib/chunkd/setup-token').read_text().strip()
    request('/odata/Setup', 204, dict(credentials, SetupToken=token))
    _, headers = request('/odata/Login', 204, credentials)
    header = headers['Set-Cookie']
    assert 'Secure' in header and 'HttpOnly' in header and 'SameSite=Strict' in header
    cookie = header.split(';')[0]
    cookie_file.write_text(cookie)
    cookie_file.chmod(0o600)
elif mode not in ('check', 'logout'):
    raise SystemExit('invalid test mode')

session = json.loads(request('/odata/GetSession()', 200)[0])['value']
assert session['Authenticated'] and not session['SetupRequired']
request('/odata/$metadata', 200)
assert json.loads(request('/odata/Servers', 200)[0])['value'] == []
if mode == 'logout':
    request('/odata/Logout', 204, {})
    request('/odata/Servers', 401)
