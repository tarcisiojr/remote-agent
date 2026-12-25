"""Usa a plataforma instalada no cluster como um usuário: entra, cria uma
sandbox, abre uma sessão, suspende, retoma e apaga."""
import json
import subprocess
import time
import urllib.error

from kube import BASE, call, in_state, kubectl, login, opener, sandbox, wait

page = opener.open(BASE + "/uma/rota/da/interface")
assert b'id="root"' in page.read() and "frame-ancestors 'none'" in page.headers["Content-Security-Policy"]
try:
    call("GET", "/api/v1/sandboxes")
    raise SystemExit("a API deveria exigir login")
except urllib.error.HTTPError as err:
    assert err.code == 401, err.code
login()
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

# O editor no navegador é outro pod: no nó da sandbox, só com o workspace dela.
org = call("GET", "/api/v1/organization")
policy = org["policy"] | {"sandbox": (org["policy"].get("sandbox") or {}) | {"webEditor": True}}
call("PUT", "/api/v1/organization", {"name": org["name"], "policy": policy})


def editor_pods():
    found = kubectl("-n", "ra-exec", "get", "pods", "-l", f"remote-agents.web-editor-of={sid}", "-o", "json")
    return json.loads(found.stdout)["items"]


def open_editor():
    call("POST", f"/api/v1/sandboxes/{sid}/web-editor", {})
    wait("editor no navegador pronto", lambda: call("GET", f"/api/v1/sandboxes/{sid}/web-editor")["editor"]["status"] == "ready")
    [found] = editor_pods()
    return found


editor = open_editor()
editor_pod = f"pod/{editor['metadata']['name']}"
node = kubectl("-n", "ra-exec", "get", pod, "-o", "jsonpath={.spec.nodeName}").stdout
assert editor["spec"]["nodeName"] == node, f"o editor deveria estar no nó da sandbox: {editor['spec']['nodeName']} e {node}"
assert editor["spec"]["automountServiceAccountToken"] is False, "o editor não fala com o cluster"
claims = [v["persistentVolumeClaim"]["claimName"] for v in editor["spec"]["volumes"] if "persistentVolumeClaim" in v]
assert claims == [f"ra-ws-{sid}"], f"o editor só recebe o workspace: {claims}"
kubectl("-n", "ra-exec", "exec", pod, "--", "sh", "-c", "echo oi > $HOME/workspace/da-sandbox; echo segredo > $HOME/.so-da-sandbox")
seen = kubectl("-n", "ra-exec", "exec", editor_pod, "--", "sh", "-c", "cat $HOME/workspace/da-sandbox; ls -A $HOME; id -u").stdout.split()
assert seen[0] == "oi" and ".so-da-sandbox" not in seen and seen[-1] != "0", f"o que o editor vê: {seen}"
print("ok: editor no nó da sandbox, só com o workspace", flush=True)

# As métricas respondem a quem o chart liberou e a mais ninguém: a sandbox
# e o editor dela alcançam o Relay e o proxy de saída, mas não esta porta deles.
for app, port in (("relay", 8080), ("egress", 3128)):
    ip = kubectl("-n", "ra-control", "get", "pods", "-l", f"app={app}", "-o", "jsonpath={.items[0].status.podIP}").stdout
    got = kubectl("-n", "ra-control", "exec", "deploy/web", "--", "wget", "-qO-", "-T", "5", f"http://{ip}:9464/metrics").stdout
    assert "remote_agents_build_info" in got, f"{app}: a coleta liberada falhou"
    probe = "curl -sk --noproxy '*' -m 5 -o /dev/null {}; echo $?"
    for who in (pod, editor_pod):
        service, metrics = (kubectl("-n", "ra-exec", "exec", who, "--", "sh", "-c", probe.format(url)).stdout.strip()
                            for url in (f"{'https' if app == 'relay' else 'http'}://{ip}:{port}/healthz", f"http://{ip}:9464/metrics"))
        assert service == "0", f"{app}: {who} deveria alcançar o serviço (curl {service})"
        assert metrics in ("7", "28"), f"{app}: {who} alcançou as métricas (curl {metrics})"
print("ok: métricas fora do alcance da sandbox", flush=True)

# O token dura 1 min aqui (test-values.yaml): depois que o primeiro vence, só está
# conectada quem renovou.
def token():
    ask = 'agentd credential $HOME/.remote-agents/agentd.sock get'
    out = kubectl("-n", "ra-exec", "exec", pod, "--", "sh", "-c", ask).stdout
    return next((line for line in out.splitlines() if line.startswith("password=")), "")


first = token()
assert first, "o agentd deveria dar o token ao git"
wait("acesso renovado", lambda: token() not in ("", first), timeout=90)
time.sleep(60)
assert in_state(sid, "running"), "a sandbox deveria continuar conectada depois de o primeiro token vencer"
print("ok: conectada depois de o primeiro token vencer", flush=True)

call("POST", f"/api/v1/sandboxes/{sid}/suspend", {})
wait("suspensa", lambda: in_state(sid, "suspended"))
wait("editor encerrado com a suspensão", lambda: not editor_pods())
call("POST", f"/api/v1/sandboxes/{sid}/resume", {})
wait("retomada", lambda: in_state(sid, "running"))
open_editor()
call("DELETE", f"/api/v1/sandboxes/{sid}")
wait("apagada", lambda: sandbox(sid) is None and not editor_pods())
