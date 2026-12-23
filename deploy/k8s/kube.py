"""O que os testes num cluster têm em comum: a API da plataforma, como um
usuário a usa, e o kubectl."""
import http.cookiejar
import json
import os
import subprocess
import sys
import time
import urllib.request

BASE = "http://localhost:18080"
# Com RA_TEST_COOKIES, o login continua no processo seguinte.
cookies = http.cookiejar.LWPCookieJar(os.environ.get("RA_TEST_COOKIES"))
opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(cookies))


def call(method, path, body=None):
    data = None if body is None else json.dumps(body).encode()
    headers = {"X-Requested-With": "teste", "Content-Type": "application/json"}
    with opener.open(urllib.request.Request(BASE + path, data, headers, method=method), timeout=60) as resp:
        raw = resp.read()
        return json.loads(raw) if raw else None


def login():
    opener.open(BASE + "/api/auth/login").read()


def kubectl(*args, stdin=None):
    return subprocess.run(["kubectl", *args], capture_output=True, text=True, input=stdin)


def fail(message):
    """Encerra o teste. As linhas com FAIL são as que o CI mostra na página da execução."""
    details = [message]
    for args in (("-n", "ra-exec", "get", "pods", "--no-headers"),
                 ("-n", "ra-control", "get", "pods", "--no-headers"),
                 ("-n", "ra-exec", "get", "events", "--field-selector", "type=Warning", "--sort-by=.lastTimestamp", "--no-headers"),
                 ("-n", "ra-control", "logs", "deploy/controlplane", "--tail", "12")):
        out = kubectl(*args)
        details += (out.stdout or out.stderr).splitlines()[-12:]
    for line in "\n".join(details).splitlines():
        print("FAIL", line, flush=True)
    raise SystemExit(1)


def wait(what, check, timeout=180):
    started = time.time()
    while time.time() < started + timeout:
        if (result := check()):
            print(f"ok: {what} ({time.time() - started:.0f}s)", flush=True)
            return result
        time.sleep(0.5)
    fail(f"tempo esgotado: {what}")


def sandbox(sid):
    return next((s for s in call("GET", "/api/v1/sandboxes?_limit=200")["results"] if s["id"] == sid), None)


def in_state(sid, state):
    s = sandbox(sid)
    if s and s["state"] == "failed":
        fail(f"a sandbox falhou: {s}")
    return s and s["state"] == state and (state != "running" or s["connected"]) and s


if __name__ == "__main__":  # o shell mostra uma falha dele do mesmo jeito
    fail(" ".join(sys.argv[1:]))
