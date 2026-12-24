"""O que os ensaios da reserva têm em comum: quem está na vez, quanto a plataforma fica
parada e como derrubar uma réplica."""
import json
import os
import subprocess
import threading
import time
import urllib.request

import kube
from kube import BASE, call, fail, in_state, kubectl, sandbox, wait
from ws import Terminal

NS = ("-n", "ra-control")
ACTIVE = "remote-agents.active=true"
STATE = os.environ["RA_TEST_STATE"]
PASSWORD = "senha-definitiva-1"
RESULTS = {}


def check(what, ok, detail=""):
    if not ok:
        fail(f"{what}: {detail}")
    print(f"ok: {what}", flush=True)


def log(message):
    print(message, flush=True)


def enter(email, password, new=None):
    call("POST", "/api/auth/password", {"email": email, "password": password, "newPassword": new})


def pods(selector="app=controlplane"):
    out = kubectl(*NS, "get", "pods", "-l", selector, "-o", "json").stdout
    return {p["metadata"]["name"]: p for p in json.loads(out or '{"items": []}')["items"]}


def ready(pod):
    return any(c["type"] == "Ready" and c["status"] == "True" for c in pod["status"].get("conditions", []))


def active(app="controlplane"):
    """O pod que recebe o tráfego. Mais de um é o pior dos erros."""
    names = [n for n, p in pods(f"app={app},{ACTIVE}").items() if "deletionTimestamp" not in p["metadata"]]
    if len(names) > 1:
        fail(f"duas réplicas recebem o tráfego: {names}")
    return names[0] if names else None


def epoch(app="controlplane"):
    return ask(f"SELECT epoch FROM {TABLES[app]}_turn")


TABLES = {"controlplane": "platform", "relay": "relay"}


def ask(query):
    out = kubectl("-n", "ra-test", "exec", "deploy/postgres", "--", "psql", "-U", "postgres", "-Atc", query).stdout
    return int(out.strip() or 0)


def settled(app="controlplane"):
    """Uma ativa, uma reserva pronta e mais ninguém. Uma réplica travada segue pronta para o
    Kubernetes por um tempo: a reserva precisa ter se apresentado há pouco."""
    now = pods(f"app={app}")
    return (len(now) == 2 and all(ready(p) and "deletionTimestamp" not in p["metadata"] for p in now.values())
            and ask(f"SELECT count(*) FROM {TABLES[app]}_reserves WHERE seen_at > now() - interval '4 seconds'") and active(app))


def answers():
    """A plataforma atende pela interface."""
    try:
        with urllib.request.urlopen(BASE + "/api/readyz", timeout=1) as resp:
            return "checks" in json.load(resp)  # a reserva responde sem elas
    except (OSError, ValueError):
        return False


class Downtime:
    """Pergunta à plataforma, pela interface, dez vezes por segundo: o maior buraco é o tempo parado."""

    def __enter__(self):
        self.good, self.stop = [], False
        self.threads = [threading.Thread(target=self._ask, args=(i,), daemon=True) for i in range(5)]
        for t in self.threads:
            t.start()
        wait("a medição começou", lambda: self.good, timeout=30)
        return self

    def _ask(self, i):
        time.sleep(i / 10)
        while not self.stop:
            started = time.time()
            if answers():
                self.good.append(time.time())
            time.sleep(max(0, started + 0.5 - time.time()))

    def answered_after(self, when):
        return any(t > when for t in self.good)

    def __exit__(self, *_):
        self.stop = True
        for t in self.threads:
            t.join()
        times = sorted(self.good)
        self.gap = max(b - a for a, b in zip(times, times[1:]))


def on_node(pod, script, app="controlplane"):
    """Roda script no nó do pod. $PID é o processo dele, e $IP, o endereço do pod."""
    p = pods(f"app={app}")[pod]
    container = p["status"]["containerStatuses"][0]["containerID"].split("//")[1]
    setup = f"PID=$(crictl inspect -o go-template --template '{{{{.info.pid}}}}' {container}); IP={p['status']['podIP']}; "
    out = subprocess.run(["docker", "exec", p["spec"]["nodeName"], "sh", "-c", setup + script], capture_output=True, text=True)
    if out.returncode:
        fail(f"no nó de {pod}: {out.stderr}")


class TerminalDowntime(Downtime):
    """O mesmo para o terminal de uma sandbox, que passa pelo Relay: abre um a cada meio
    segundo e conta os que mostram a sessão. Um que fica preso não segura os outros."""

    def __init__(self, state):
        self.state = state

    def __enter__(self):
        self.good, self.stop = [], False
        self.threads = [threading.Thread(target=self._launch, daemon=True)]
        self.threads[0].start()
        wait("a medição do terminal começou", lambda: self.good, timeout=30)
        return self

    def _launch(self):
        while not self.stop:
            threading.Thread(target=self._open, daemon=True).start()
            time.sleep(0.5)

    def _open(self):
        try:
            opened = Terminal(terminal_path(self.state), kube.cookies)
        except OSError:
            return
        until = time.time() + 5
        while not opened.frames and not opened.closed and time.time() < until:
            time.sleep(0.02)
        if opened.frames:
            self.good.append(opened.frames[0][0])
        opened.close()


def take_over(what, how, limit, undo=None, during=None, app="controlplane", measure=Downtime):
    """Derruba a ativa com how e espera a reserva atender. Devolve a que caiu."""
    old, turn = wait(f"{what}: ativa e reserva prontas", lambda: settled(app)), epoch(app)
    with measure() as down:
        started = time.time()
        how(old)
        wait(f"{what}: a outra assumiu", lambda: active(app) not in (None, old) or epoch(app) > turn and active(app), timeout=120)
        # Depois da troca: antes dela, quem respondia era a outra.
        taken = time.time()
        wait(f"{what}: a plataforma responde", lambda: down.answered_after(taken), timeout=60)
        if during:
            during(old)
        if undo:
            undo(old)
        time.sleep(3)
    log(f"{what}: {len(down.good)} respostas em {time.time() - started:.0f}s")
    check(f"{what}: a vez trocou uma vez só", epoch(app) == turn + 1, f"{turn} -> {epoch(app)}")
    check(f"{what}: parada de {down.gap:.1f}s", down.gap < limit, f"o limite é {limit}s")
    RESULTS[what] = down.gap
    return old


def alive(state, what):
    """A sandbox continua ligada, com a mesma sessão, e o terminal responde."""
    sid = state["sandbox"]
    wait(f"{what}: a plataforma atende", answers)  # o Service leva um instante para seguir o rótulo
    wait(f"{what}: a sandbox continua com a sessão", lambda: (s := in_state(sid, "running")) and any(x["name"] == "obra" for x in s["sessions"]))
    out = kubectl("-n", "ra-exec", "get", "pod", state["pod"], "-o", "jsonpath={.metadata.uid} {.status.containerStatuses[0].restartCount}").stdout
    check(f"{what}: a sandbox é a mesma", out == state["uid"], out)


def terminal_path(state):
    return f"/api/v1/sandboxes/{state['sandbox']}/sessions/obra/terminal?cols=80&rows=24"


def terminal(state, tries=60):
    for _ in range(tries):
        try:
            return Terminal(terminal_path(state), kube.cookies)
        except OSError:
            time.sleep(0.5)
    fail("o terminal não reabriu")


def before():
    wait("a plataforma atende", answers)
    enter("dona@example.com", "senha-de-teste-1", PASSWORD)
    kube.cookies.save(ignore_discard=True)
    sid = call("POST", "/api/v1/sandboxes", {"blueprint": "linux-claude"})["id"]
    wait("sandbox rodando na versão publicada", lambda: in_state(sid, "running"))
    call("POST", f"/api/v1/sandboxes/{sid}/sessions", {"name": "obra"})
    wait("sessão aberta", lambda: any(x["name"] == "obra" for x in sandbox(sid)["sessions"]))
    pod = next(p for p in kubectl("-n", "ra-exec", "get", "pods", "-o", "name").stdout.split() if sid in p).split("/")[1]
    uid = kubectl("-n", "ra-exec", "get", "pod", pod, "-o", "jsonpath={.metadata.uid} {.status.containerStatuses[0].restartCount}").stdout
    guest = call("POST", "/api/v1/access/people", {"email": "visita@example.com", "name": "Visita", "role": "dev"})
    team = call("POST", "/api/v1/teams", {"name": "acme"})["id"]  # só se convida quem divide um time
    for email in ("dona@example.com", "visita@example.com"):
        call("POST", f"/api/v1/teams/{team}/members", {"email": email, "role": "member"})
    with open(STATE, "w") as f:
        json.dump({"sandbox": sid, "pod": pod, "uid": uid, "guest": guest["password"]}, f)


def screen_closes(what, state):
    """A tela que estava aberta na réplica perdida precisa cair, para a pessoa reconectar."""
    opened = terminal(state)
    wait(f"{what}: a tela está aberta", lambda: opened.frames)
    started = time.time()

    def closed(_=None):
        wait(f"{what}: a tela aberta caiu, e o navegador reconecta", lambda: opened.closed, timeout=90)
        RESULTS[f"{what}, tela já aberta"] = opened.closed - started
        terminal(state).close()
    return closed


def evict(pod):
    body = {"apiVersion": "policy/v1", "kind": "Eviction", "metadata": {"name": pod, "namespace": "ra-control"}}
    return subprocess.run(["kubectl", "create", "--raw", f"/api/v1/namespaces/ra-control/pods/{pod}/eviction", "-f", "-"],
                          input=json.dumps(body), capture_output=True, text=True)
