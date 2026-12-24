"""Derruba a réplica ativa do control plane de vários jeitos, mede quanto a plataforma fica
parada e confere o que não pode acontecer: duas ativas, uma sandbox perdida, um convite
encerrado que volta. Partes: before (na versão publicada), stuck (ligando a opção
com uma réplica nova que não sobe), during (com a reserva) e after."""
import base64
import http.cookiejar
import json
import os
import ssl
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.request

import kube
from kube import BASE, call, fail, in_state, kubectl, sandbox, wait
from ws import Terminal

NS = ("-n", "ra-control")
ACTIVE = "remote-agents.active=true"
STATE = os.environ["RA_TEST_STATE"]
PASSWORD = "senha-definitiva-1"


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


def active():
    """O pod que recebe o tráfego. Mais de um é o pior dos erros."""
    names = [n for n, p in pods("app=controlplane," + ACTIVE).items() if "deletionTimestamp" not in p["metadata"]]
    if len(names) > 1:
        fail(f"duas réplicas recebem o tráfego: {names}")
    return names[0] if names else None


def epoch():
    out = kubectl("-n", "ra-test", "exec", "deploy/postgres", "--", "psql", "-U", "postgres", "-Atc", "SELECT epoch FROM platform_turn").stdout
    return int(out.strip() or 0)


def settled():
    """Uma ativa, uma reserva pronta e mais ninguém."""
    now = pods()
    return len(now) == 2 and all(ready(p) and "deletionTimestamp" not in p["metadata"] for p in now.values()) and active()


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
            try:
                with urllib.request.urlopen(BASE + "/api/readyz", timeout=1) as resp:
                    if "checks" in json.load(resp):  # a reserva responde sem elas
                        self.good.append(time.time())
            except (OSError, ValueError):
                pass
            time.sleep(max(0, started + 0.5 - time.time()))

    def answered_after(self, when):
        return any(t > when for t in self.good)

    def __exit__(self, *_):
        self.stop = True
        for t in self.threads:
            t.join()
        times = sorted(self.good)
        self.gap = max(b - a for a, b in zip(times, times[1:]))


def on_node(pod, script):
    """Roda script no nó do pod. $PID é o processo do control plane, e $IP, o endereço do pod."""
    p = pods()[pod]
    container = p["status"]["containerStatuses"][0]["containerID"].split("//")[1]
    setup = f"PID=$(crictl inspect -o go-template --template '{{{{.info.pid}}}}' {container}); IP={p['status']['podIP']}; "
    out = subprocess.run(["docker", "exec", p["spec"]["nodeName"], "sh", "-c", setup + script], capture_output=True, text=True)
    if out.returncode:
        fail(f"no nó de {pod}: {out.stderr}")


def take_over(what, how, limit, undo=None, during=None):
    """Derruba a ativa com how e espera a reserva atender. Devolve quanto levou."""
    old, turn = wait(f"{what}: ativa e reserva prontas", settled), epoch()
    with Downtime() as down:
        started = time.time()
        how(old)
        wait(f"{what}: a outra assumiu", lambda: active() not in (None, old) or epoch() > turn and active(), timeout=120)
        # Depois da troca: antes dela, quem respondia era a outra.
        taken = time.time()
        wait(f"{what}: a plataforma responde", lambda: down.answered_after(taken), timeout=60)
        if during:
            during(old)
        if undo:
            undo(old)
        time.sleep(3)
    log(f"{what}: {len(down.good)} respostas em {time.time() - started:.0f}s")
    check(f"{what}: a vez trocou uma vez só", epoch() == turn + 1, f"{turn} -> {epoch()}")
    check(f"{what}: parada de {down.gap:.1f}s", down.gap < limit, f"o limite é {limit}s")
    RESULTS[what] = down.gap
    return old


RESULTS = {}


def alive(state, what):
    """A sandbox continua ligada, com a mesma sessão, e o terminal responde."""
    sid = state["sandbox"]
    wait(f"{what}: a sandbox continua com a sessão", lambda: (s := in_state(sid, "running")) and any(x["name"] == "obra" for x in s["sessions"]))
    out = kubectl("-n", "ra-exec", "get", "pod", state["pod"], "-o", "jsonpath={.metadata.uid} {.status.containerStatuses[0].restartCount}").stdout
    check(f"{what}: a sandbox é a mesma", out == state["uid"], out)


def terminal(state, tries=60):
    path = f"/api/v1/sandboxes/{state['sandbox']}/sessions/obra/terminal?cols=80&rows=24"
    for _ in range(tries):
        try:
            return Terminal(path, kube.cookies)
        except OSError:
            time.sleep(0.5)
    fail("o terminal não reabriu")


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


def before():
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


def as_controlplane(method, pod, patch=None):
    """Pede à API do cluster com a conta do control plane. Devolve o status e a resposta."""
    view = lambda path: kubectl("config", "view", "--raw", "-o", f"jsonpath={{.clusters[0].cluster.{path}}}").stdout
    trust = ssl.create_default_context(cadata=base64.b64decode(view("certificate-authority-data")).decode())
    headers = {"Authorization": "Bearer " + kubectl(*NS, "create", "token", "controlplane").stdout.strip(), "Content-Type": "application/merge-patch+json"}
    request = urllib.request.Request(f"{view('server')}/api/v1/namespaces/ra-control/pods/{pod}", patch and json.dumps(patch).encode(), headers, method=method)
    try:
        with urllib.request.urlopen(request, context=trust, timeout=15) as resp:
            return resp.status, ""
    except urllib.error.HTTPError as err:
        return err.code, json.load(err)["message"]


def refuses_other_changes():
    """A permissão nova só serve para o rótulo, e só nas réplicas do control plane."""
    mine, relay = active(), next(iter(pods("app=relay")))
    image = pods()[mine]["spec"]["containers"]
    image[0]["image"] = "example.com/outra"
    label = {"metadata": {"labels": {"remote-agents.active": "true"}}}
    status, why = as_controlplane("PATCH", mine, label)
    check("o control plane muda o próprio rótulo", status == 200, why)
    for what, pod, patch in (("a imagem", mine, {"spec": {"containers": image}}),
                             ("outro rótulo", mine, {"metadata": {"labels": {"app": "relay"}}}),
                             ("uma anotação", mine, {"metadata": {"annotations": {"x": "y"}}}),
                             ("o rótulo do Relay", relay, label)):
        status, why = as_controlplane("PATCH", pod, patch)
        check(f"o cluster recusa {what}", status in (403, 422) and "o control plane" in why, (status, why))
    check("o cluster recusa apagar um pod", as_controlplane("DELETE", relay)[0] == 403)


def evict(pod):
    body = {"apiVersion": "policy/v1", "kind": "Eviction", "metadata": {"name": pod, "namespace": "ra-control"}}
    return subprocess.run(["kubectl", "create", "--raw", f"/api/v1/namespaces/ra-control/pods/{pod}/eviction", "-f", "-"],
                          input=json.dumps(body), capture_output=True, text=True)


def during():
    with open(STATE) as f:
        state = json.load(f)
    sid = state["sandbox"]
    wait("ativa e reserva prontas depois de ligar a opção", settled)
    alive(state, "atualização da versão publicada")
    refuses_other_changes()

    owner = kube.opener
    guest_cookies = http.cookiejar.CookieJar()
    guest = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(guest_cookies))
    kube.opener = guest
    enter("visita@example.com", state["guest"], PASSWORD)
    kube.opener = owner
    invite = f"/api/v1/sandboxes/{sid}/sessions/obra/shares"
    share = lambda: call("POST", invite, {"email": "visita@example.com", "seconds": 3600})["shares"][0]["id"]
    watch = lambda which: Terminal(f"/api/v1/shared-sessions/{which}/terminal", guest_cookies)

    # Congelada, com a tela de um convidado aberta. O convite acaba na outra réplica; solta,
    # a antiga não pode mostrar mais nada, nem atender ninguém.
    first = share()
    seen = watch(first)
    wait("o convidado vê a sessão", lambda: seen.frames)
    typed = terminal(state)

    def revoke(_):
        call("DELETE", f"/api/v1/sandboxes/{sid}/shares/{first}")
        again = terminal(state)
        wait("o terminal reaberto mostra a sessão", lambda: again.frames)
        again.close()

    def thaw(old):
        at = time.time()
        on_node(old, "kill -CONT $PID")
        wait("a que estava congelada termina e fecha as telas", lambda: seen.closed and typed.closed)
        late = [data for when, data in seen.frames if when > at]
        check("nada chega à tela do convite encerrado", not late, late[:3])
        wait("ela volta como reserva", settled)

    take_over("congelada (SIGSTOP)", lambda old: on_node(old, "kill -STOP $PID"), 30, undo=thaw, during=revoke)
    try:
        ended = watch(first)
        wait("o convite encerrado durante a troca não volta", lambda: ended.closed, timeout=20)
        check("a recusa diz que o acesso acabou", ended.code in (4403, 4404) and not ended.frames, (ended.code, ended.frames[:1]))
    except ConnectionError as err:
        print(f"ok: o convite encerrado durante a troca não volta ({err})", flush=True)
    alive(state, "congelada")

    second = share()
    seen = watch(second)
    wait("um convite novo funciona", lambda: seen.frames)
    take_over("morta sem aviso (SIGKILL)", lambda old: on_node(old, "kill -KILL $PID"), 30)
    seen = watch(second)
    wait("o convite que continua valendo reabre", lambda: seen.frames)
    alive(state, "morta sem aviso")

    # Travada e esquecida: ninguém a descongela, e o Kubernetes a reinicia.
    wait("ativa e reserva prontas", settled)
    take_over("travada", lambda old: on_node(old, "kill -STOP $PID"), 30, during=screen_closes("travada", state))

    rule = "iptables -{0} FORWARD -s $IP -j DROP; iptables -{0} FORWARD -d $IP -j DROP"
    wait("ativa e reserva prontas", settled)
    old = take_over("isolada da rede", lambda old: on_node(old, rule.format("I")), 30, during=screen_closes("isolada da rede", state), undo=lambda old: on_node(old, rule.format("D")))
    logs = kubectl(*NS, "logs", old, "--previous", "--tail", "5").stdout
    check("a isolada parou sozinha", "perdeu a vez" in logs, logs)
    alive(state, "isolada")

    take_over("parada pedida (pod apagado)", lambda old: kubectl(*NS, "delete", "pod", old, "--wait=false"), 15)
    alive(state, "parada pedida")

    # Esvaziar os nós: a segunda réplica só sai quando houver outra pronta.
    wait("ativa e reserva prontas", settled)
    mine = active()
    other = next(n for n in pods() if n != mine)
    check("a ativa pode sair do nó", evict(mine).returncode == 0)
    refused = evict(other)
    check("a única que sobrou não pode", refused.returncode != 0 and "disruption budget" in refused.stderr, refused.stderr)
    wait("ativa e reserva prontas de novo", settled)

    take_over("atualização", lambda _: kubectl(*NS, "set", "env", "deploy/controlplane", "RODADA=2"), 15)
    wait("a atualização terminou", settled)
    alive(state, "atualização")

    # O banco cai por mais que o prazo e volta: ninguém fica na vez sem ele. Derruba o processo
    # principal, e o Service fica sem destino até a hora de voltar.
    mine, turn = active(), epoch()
    route = lambda app: kubectl("-n", "ra-test", "patch", "service", "postgres", "-p", json.dumps({"spec": {"selector": {"app": app}}}))
    with Downtime() as down:
        route("ninguem")
        kubectl("-n", "ra-test", "exec", "deploy/postgres", "--", "sh", "-c", "kill -INT 1")
        wait("sem o banco, a ativa sai da vez", lambda: "perdeu a vez" in kubectl(*NS, "logs", mine, "--previous", "--tail", "5").stdout, timeout=60)
        time.sleep(10)
        kubectl("-n", "ra-test", "rollout", "status", "deploy/postgres", "--timeout", "60s")
        check("sem o banco, ninguém troca de vez", epoch() == turn, epoch())
        route("postgres")
        back = time.time()
        wait("com o banco de volta, uma assume", lambda: down.answered_after(back), timeout=90)
        RESULTS["banco de volta"] = next(t for t in sorted(down.good) if t > back) - back
    check(f"banco de volta: {RESULTS['banco de volta']:.1f}s até atender", RESULTS["banco de volta"] < 30)
    check("depois do banco, a vez trocou uma vez só", epoch() == turn + 1, f"{turn} -> {epoch()}")
    wait("ativa e reserva prontas depois do banco", settled)
    alive(state, "banco fora")
    print("tempo parado:", json.dumps({k: round(v, 1) for k, v in RESULTS.items()}, ensure_ascii=False), flush=True)


def stuck():
    wait("a réplica nova não sobe", lambda: any(not ready(p) for p in pods().values()))
    with Downtime() as down:
        time.sleep(20)
    check("ligando a opção com uma réplica que não sobe, a antiga atende", down.gap < 3, f"parada de {down.gap:.1f}s")


def after():
    with open(STATE) as f:
        state = json.load(f)
    wait("uma réplica só, sem a opção", lambda: len(pods()) == 1 and all(ready(p) for p in pods().values()))
    alive(state, "opção desligada")
    call("DELETE", f"/api/v1/sandboxes/{state['sandbox']}")
    wait("sandbox apagada", lambda: sandbox(state["sandbox"]) is None)


if sys.argv[1] != "before":
    kube.cookies.load(ignore_discard=True)
{"before": before, "stuck": stuck, "during": during, "after": after}[sys.argv[1]]()
