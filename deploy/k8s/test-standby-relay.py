"""Derruba a réplica ativa do Relay de vários jeitos, e o nó com ela e a do control plane
juntas, e mede quanto os terminais ficam parados. Partes: before (na versão publicada),
upgrade (durante a troca para este código), during (com a reserva) e after."""
import base64
import hashlib
import hmac
import http.cookiejar
import json
import os
import subprocess
import sys
import time
import urllib.request

import kube
from kube import call, fail, in_state, kubectl, sandbox, wait
from standby import (NS, PASSWORD, RESULTS, STATE, Downtime, TerminalDowntime, active, alive, before, check, enter, epoch,
                     evict, on_node, pods, ready, screen_closes, settled, take_over, terminal)
from ws import Terminal

LOST = os.environ.get("RA_TEST_LOST_NODE", "")


def state_now():
    with open(STATE) as f:
        return json.load(f)


def both():
    return settled() and settled("relay")


def upgrade():
    """Mede os terminais até as duas réplicas novas de cada um estarem de pé."""
    state = state_now()
    with TerminalDowntime(state) as down:
        wait("a atualização começou", lambda: any("remote-agents.standby" in p["metadata"]["labels"] for p in pods("app=relay").values()))
        wait("ativa e reserva do Relay e do control plane prontas", both, timeout=300)
        since = time.time()
        wait("o terminal responde", lambda: down.answered_after(since), timeout=60)
    print(f"atualização da versão publicada: terminal parado por {down.gap:.1f}s", flush=True)
    check("a atualização não deixa os terminais fora por muito tempo", down.gap < 90, f"{down.gap:.1f}s")


def together():
    """Leva as duas ativas para o nó que vai cair, entregando a vez até calhar."""
    for app in ("controlplane", "relay"):
        for _ in range(4):
            wait(f"{app}: ativa e reserva prontas", lambda: settled(app))
            mine = active(app)
            if pods(f"app={app}")[mine]["spec"]["nodeName"] == LOST:
                break
            kubectl(*NS, "delete", "pod", mine, "--wait=false")
            wait(f"{app}: a outra assumiu", lambda: active(app) not in (None, mine))
        else:
            fail(f"a ativa de {app} não foi para {LOST}")


def docker(*args):
    out = subprocess.run(["docker", *args], capture_output=True, text=True)
    if out.returncode:
        fail(f"docker {args[0]}: {out.stderr}")


def lost_node(state):
    """O nó das duas ativas some sem fechar conexão nenhuma, e depois volta de onde parou."""
    what = "nó perdido com as duas ativas"
    together()
    wait("ativas e reservas prontas", both)
    old, turns = {a: active(a) for a in ("controlplane", "relay")}, {a: epoch(a) for a in ("controlplane", "relay")}
    opened = terminal(state)
    wait(f"{what}: a tela está aberta", lambda: opened.frames)
    with Downtime() as api, TerminalDowntime(state) as screens:
        started = time.time()
        # Só com a pausa, o kernel do nó ainda responderia às conexões abertas.
        docker("exec", LOST, "iptables", "-t", "raw", "-I", "PREROUTING", "-i", "eth0", "-j", "DROP")
        docker("pause", LOST)
        try:
            for app in old:
                wait(f"{what}: {app} assumiu no outro nó", lambda: active(app) not in (None, old[app]), timeout=120)
                RESULTS[f"{what}, {app} com a vez"] = time.time() - started
            taken = time.time()
            wait(f"{what}: a plataforma responde", lambda: api.answered_after(taken), timeout=60)
            wait(f"{what}: o terminal responde", lambda: screens.answered_after(taken), timeout=90)
            wait(f"{what}: a tela aberta caiu", lambda: opened.closed, timeout=60)
        finally:
            docker("unpause", LOST)
            docker("exec", LOST, "iptables", "-t", "raw", "-D", "PREROUTING", "-i", "eth0", "-j", "DROP")
        time.sleep(5)
    for name, down, limit in (("interface", api, 40), ("terminal", screens, 50)):
        RESULTS[f"{what}, {name}"] = down.gap
        check(f"{what}: {name} parada por {down.gap:.1f}s", down.gap < limit, f"o limite é {limit}s")
    wait("com o nó de volta, ativas e reservas prontas", both, timeout=300)
    for app, turn in turns.items():
        check(f"{what}: a vez de {app} trocou uma vez só", epoch(app) == turn + 1, f"{turn} -> {epoch(app)}")
    alive(state, what)


def sandbox_token(sid):
    """O token que o control plane daria à sandbox agora."""
    key = base64.b64decode(kubectl(*NS, "get", "secret", "remote-agents", "-o", "jsonpath={.data.AGENT_KEY}").stdout)
    kid = hashlib.sha256(b"remote-agents key id\n" + key).hexdigest()[:8]
    payload = f"v2.a.{kid}.{sid}.{int(time.time() * 1000)}.{int(time.time()) + 1800}"
    return payload + "." + base64.urlsafe_b64encode(hmac.new(key, payload.encode(), hashlib.sha256).digest()).decode().rstrip("=")


def relay_says(state, token):
    """O que o Relay na vez responde a este token, pelo caminho das sandboxes: 426 é aceito, sem
    o WebSocket, e 401, recusado."""
    ask = """curl -sk --http1.1 --noproxy '*' -m 5 -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $0" "$(echo "$AGENTD_RELAY_URL" | sed s/^ws/http/)/v1/agent/connect" """
    return kubectl("-n", "ra-exec", "exec", state["pod"], "--", "sh", "-c", ask, token).stdout


def during():
    state = state_now()
    sid = state["sandbox"]
    relay = {"app": "relay", "measure": lambda: TerminalDowntime(state)}
    wait("ativas e reservas prontas", both)
    alive(state, "atualização da versão publicada")

    owner = kube.opener
    guest_cookies = http.cookiejar.CookieJar()
    kube.opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(guest_cookies))
    enter("visita@example.com", state["guest"], PASSWORD)
    kube.opener = owner
    first = call("POST", f"/api/v1/sandboxes/{sid}/sessions/obra/shares", {"email": "visita@example.com", "seconds": 3600})["shares"][0]["id"]
    seen = Terminal(f"/api/v1/shared-sessions/{first}/terminal", guest_cookies)
    wait("o convidado vê a sessão", lambda: seen.frames)
    typed = terminal(state)

    # Congelado, com telas abertas por ele. O convite acaba com o Relay congelado; solto, ele
    # não mostra mais nada.
    def revoke(_):
        call("DELETE", f"/api/v1/sandboxes/{sid}/shares/{first}")

    def thaw(old):
        at = time.time()
        on_node(old, "kill -CONT $PID", "relay")
        wait("as telas do Relay congelado caem", lambda: seen.closed and typed.closed)
        late = [data for opened in (seen, typed) for when, data in opened.frames if when > at]
        check("nada chega às telas do Relay que perdeu a vez", not late, late[:3])
        wait("ele volta como reserva", lambda: settled("relay"))

    turn = epoch()
    freeze = lambda old: on_node(old, "kill -STOP $PID", "relay")
    # Outra sandbox perde o acesso com o Relay congelado: ele não fica sabendo, e quem assume, sim.
    lost = call("POST", "/api/v1/sandboxes", {"blueprint": "linux-claude"})["id"]
    wait("a outra sandbox está rodando", lambda: in_state(lost, "running"))
    token = sandbox_token(lost)
    check("o token dela vale", relay_says(state, token) == "426", relay_says(state, token))

    def freeze_and_cut(old):
        freeze(old)
        call("DELETE", f"/api/v1/sandboxes/{lost}")

    take_over("Relay congelado (SIGSTOP)", freeze_and_cut, 40, undo=thaw, during=revoke, **relay)
    said = wait("o Relay que assumiu responde às sandboxes", lambda: (code := relay_says(state, token)) in ("401", "426") and code, timeout=60)
    check("quem assumiu recusa o acesso cortado antes dele", said == "401", said)
    check("e aceita os outros", relay_says(state, sandbox_token(state["sandbox"])) == "426")
    alive(state, "Relay congelado")
    take_over("Relay morto sem aviso (SIGKILL)", lambda old: on_node(old, "kill -KILL $PID", "relay"), 40, **relay)
    alive(state, "Relay morto sem aviso")
    # Travado e esquecido: o Kubernetes o reinicia.
    wait("ativa e reserva prontas", lambda: settled("relay"))
    take_over("Relay travado", freeze, 40, during=screen_closes("Relay travado", state), **relay)

    rule = "iptables -{0} FORWARD -s $IP -j DROP; iptables -{0} FORWARD -d $IP -j DROP"
    wait("ativa e reserva prontas", lambda: settled("relay"))
    old = take_over("Relay isolado da rede", lambda old: on_node(old, rule.format("I"), "relay"), 45,
                    during=screen_closes("Relay isolado da rede", state), undo=lambda old: on_node(old, rule.format("D"), "relay"), **relay)
    logs = kubectl(*NS, "logs", old, "--previous", "--tail", "5").stdout
    check("o isolado parou sozinho", "perdeu a vez" in logs, logs)
    alive(state, "Relay isolado")

    take_over("Relay, parada pedida", lambda old: kubectl(*NS, "delete", "pod", old, "--wait=false"), 20, **relay)
    wait("ativa e reserva prontas", lambda: settled("relay"))
    mine = active("relay")
    other = next(n for n in pods("app=relay") if n != mine)
    check("o Relay ativo pode sair do nó", evict(mine).returncode == 0)
    refused = evict(other)
    check("o único que sobrou não pode", refused.returncode != 0 and "disruption budget" in refused.stderr, refused.stderr)
    wait("ativa e reserva prontas de novo", lambda: settled("relay"))
    take_over("Relay, atualização", lambda _: kubectl(*NS, "set", "env", "deploy/relay", "RODADA=2"), 20, **relay)
    wait("a atualização terminou", lambda: settled("relay"))
    check("nada disso trocou a vez do control plane", epoch() == turn, f"{turn} -> {epoch()}")

    # O contrário também: o Relay segue na vez dele quando o control plane troca.
    held = epoch("relay")
    take_over("control plane congelado, com o Relay no ar", lambda old: on_node(old, "kill -STOP $PID"), 30,
              undo=lambda old: on_node(old, "kill -CONT $PID"))
    check("a queda do control plane não tira a vez do Relay", epoch("relay") == held, f"{held} -> {epoch('relay')}")
    lost_node(state)
    print("tempo parado:", json.dumps({k: round(v, 1) for k, v in RESULTS.items()}, ensure_ascii=False), flush=True)


def after():
    state = state_now()
    for app in ("controlplane", "relay"):
        wait(f"{app}: uma réplica só, sem a opção", lambda: len(pods(f"app={app}")) == 1 and all(ready(p) for p in pods(f"app={app}").values()))
    alive(state, "opção desligada")
    terminal(state).close()
    call("DELETE", f"/api/v1/sandboxes/{state['sandbox']}")
    wait("sandbox apagada", lambda: sandbox(state["sandbox"]) is None)


if sys.argv[1] != "before":
    kube.cookies.load(ignore_discard=True)
{"before": before, "upgrade": upgrade, "during": during, "after": after}[sys.argv[1]]()
