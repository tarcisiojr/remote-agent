"""Usa a plataforma instalada no cluster como um usuário: entra, cria uma
sandbox, abre uma sessão, suspende, retoma e apaga."""
import http.cookiejar
import json
import subprocess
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
    return next((s for s in call("GET", "/api/v1/sandboxes?_limit=200")["results"] if s["id"] == sid), None)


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

# As ferramentas da plataforma chegam ao Claude Code por TLS, com a CA do Relay.
# O evento "init" sai antes de qualquer chamada ao modelo: não precisa de login.
script = """
pid=$(pgrep -x claude | head -1)
export $(tr '\\0' '\\n' < /proc/$pid/environ | grep ^NODE_EXTRA_CA_CERTS=)
timeout 60 /opt/agents/claude/bin/claude -p --mcp-config=$HOME/.remote-agents/mcp.json --output-format stream-json --verbose oi < /dev/null
"""
pods = subprocess.run(["kubectl", "-n", "ra-exec", "get", "pods", "-o", "name"], capture_output=True, text=True, check=True).stdout.split()
pod = next(p for p in pods if sid in p)
out = subprocess.run(["kubectl", "-n", "ra-exec", "exec", pod, "--", "sh", "-c", script], capture_output=True, text=True)
events = [json.loads(line) for line in out.stdout.splitlines() if line.startswith("{")]
init = next((e for e in events if e.get("subtype") == "init"), None)
if not init or [m["status"] for m in init["mcp_servers"] if m["name"] == "remote-agents"] != ["connected"]:
    raise SystemExit(f"ferramentas da plataforma fora do ar: {init and init['mcp_servers']} {out.stderr[-500:]}")
print("ok: ferramentas da plataforma conectadas ao agente", flush=True)

call("POST", f"/api/v1/sandboxes/{sid}/suspend", {})
wait("suspensa", lambda: in_state(sid, "suspended"))
call("POST", f"/api/v1/sandboxes/{sid}/resume", {})
wait("retomada", lambda: in_state(sid, "running"))
call("DELETE", f"/api/v1/sandboxes/{sid}")
wait("apagada", lambda: sandbox(sid) is None)
