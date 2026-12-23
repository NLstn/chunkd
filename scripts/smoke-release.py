"""Exercise the actual standalone binary with disposable administrator data."""
import http.cookiejar
import json
import os
import pathlib
import re
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request

binary = str(pathlib.Path(sys.argv[1]).resolve())
with socket.socket() as sock:
    sock.bind(("127.0.0.1", 0))
    port = sock.getsockname()[1]
origin = f"http://127.0.0.1:{port}"
with tempfile.TemporaryDirectory() as working:
    data = pathlib.Path(working) / "data"
    env = dict(os.environ, CHUNKD_DEV="true", CHUNKD_ORIGIN=origin,
               CHUNKD_LISTEN=f"127.0.0.1:{port}", CHUNKD_DATA_DIR=str(data))
    with open(pathlib.Path(working) / "daemon.log", "w+") as log:
        proc = subprocess.Popen([binary], cwd=working, env=env, stdout=log, stderr=log)
        opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))

        def request(path, status, payload=None, csrf=True):
            headers = {}
            body = None
            if payload is not None:
                body = json.dumps(payload).encode()
                headers["Content-Type"] = "application/json"
                if csrf:
                    headers.update(Origin=origin, **{"X-Chunkd-Request": "1"})
            req = urllib.request.Request(origin + path, data=body, headers=headers)
            try:
                response = opener.open(req, timeout=5)
            except urllib.error.HTTPError as error:
                response = error
            with response:
                assert response.code == status, (path, response.code, status)
                return response.read(), response.headers

        try:
            for _ in range(100):
                try:
                    html, headers = request("/", 200)
                    break
                except urllib.error.URLError:
                    if proc.poll() is not None:
                        raise RuntimeError("daemon exited")
                    time.sleep(.1)
            else:
                raise RuntimeError("daemon did not start")
            assert "text/html" in headers["Content-Type"]
            assets = re.findall(rb'(?:src|href)="(/assets/[^"]+)"', html)
            assert any(a.endswith(b".js") for a in assets)
            assert any(a.endswith(b".css") for a in assets)
            for asset in assets:
                body, headers = request(asset.decode(), 200)
                assert body and "text/html" not in headers["Content-Type"]
            request("/assets/missing.js", 404)
            request("/setup-token", 404)
            request("/odata/$metadata", 401)
            request("/odata/Servers", 401)
            session, _ = request("/odata/GetSession()", 200)
            assert json.loads(session)["value"]["SetupRequired"]
            credentials = {"Username": "smoke-admin", "Password": "disposable-smoke-123"}
            setup = dict(credentials, SetupToken=(data / "setup-token").read_text().strip())
            request("/odata/Setup", 403, setup, csrf=False)
            request("/odata/Setup", 204, setup)
            request("/odata/Login", 204, credentials)
            request("/odata/$metadata", 200)
            request("/odata/Servers", 200)
            request("/odata/Logout", 204, {})
            request("/odata/Servers", 401)
            print("Embedded UI/assets and same-origin setup/login/logout passed")
        except Exception:
            log.seek(0)
            print(log.read(), file=sys.stderr)
            raise
        finally:
            proc.terminate()
            proc.wait(timeout=60)
