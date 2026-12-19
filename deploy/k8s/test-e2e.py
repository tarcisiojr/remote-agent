"""Usa a plataforma instalada no cluster como um usuário: entra, cria uma
sandbox, abre uma sessão, suspende, retoma e apaga."""
import http.cookiejar
import json
import time
import urllib.error
import urllib.request

BASE = "http://localhost:18080"
opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))


def call(method, path, body=None):
    data = None if body is None else json.dumps(body).encode()
    headers = {"X-Requested-With": "teste", "Content-Type": "application/json"}
    with opener.open(urllib.request.Request(BASE + path, data, headers, method=method)) as resp:
        raw = resp.read()
        return json.loads(raw) if raw else None


def wait(what, check, timeout=180):
    deadline = time.time() + timeout
    while time.time() < deadline:
        if (result := check()):
            print("ok:", what, flush=True)
            return result
        time.sleep(0.5)
    raise SystemExit(f"tempo esgotado: {what}")


def sandbox(sid):
    return next((s for s in call("GET", "/api/v1/sandboxes")["items"] if s["id"] == sid), None)


def in_state(sid, state):
    s = sandbox(sid)
    if s and s["state"] == "failed":
        raise SystemExit(f"a sandbox falhou: {s}")
    return s and s["state"] == state and (state != "running" or s["connected"]) and s


page = opener.open(BASE + "/uma/rota/da/interface")
assert b'id="root"' in page.read() and "frame-ancestors 'none'" in page.headers["Content-Security-Policy"]
try:
    call("GET", "/api/v1/sandboxes")
    raise SystemExit("a API deveria exigir login")
except urllib.error.HTTPError as err:
    assert err.code == 401, err.code
opener.open(BASE + "/api/auth/login").read()
print("ok: interface e login")

sid = call("POST", "/api/v1/sandboxes", {"blueprint": "linux-claude"})["id"]
wait("sandbox rodando e conectada por TLS", lambda: in_state(sid, "running"))
call("POST", f"/api/v1/sandboxes/{sid}/sessions", {"name": "teste"})
wait("sessão do agente aberta", lambda: any(x["name"] == "teste" for x in sandbox(sid)["sessions"]))
call("POST", f"/api/v1/sandboxes/{sid}/suspend", {})
wait("suspensa", lambda: in_state(sid, "suspended"))
call("POST", f"/api/v1/sandboxes/{sid}/resume", {})
wait("retomada", lambda: in_state(sid, "running"))
call("DELETE", f"/api/v1/sandboxes/{sid}")
wait("apagada", lambda: sandbox(sid) is None)
