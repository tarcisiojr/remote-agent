"""Derruba a réplica ativa do control plane de vários jeitos, mede quanto a plataforma fica
parada e confere o que não pode acontecer: duas ativas, uma sandbox perdida, um convite
encerrado que volta. Partes: before (na versão publicada), stuck (ligando a opção
com uma réplica nova que não sobe), during (com a reserva) e after."""
import base64
import http.cookiejar
import json
import ssl
import sys
import time
import urllib.error
import urllib.request

import kube
from kube import call, kubectl, sandbox, wait
from standby import (NS, PASSWORD, RESULTS, STATE, Downtime, active, alive, before, check, enter, epoch, evict, on_node, pods,
                     ready, screen_closes, settled, take_over, terminal)
from ws import Terminal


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
    """A permissão nova só serve para o rótulo, e só nas réplicas do control plane e do Relay."""
    mine, relay, web = active(), next(iter(pods("app=relay"))), next(iter(pods("app=web")))
    image = pods()[mine]["spec"]["containers"]
    image[0]["image"] = "example.com/outra"
    label = {"metadata": {"labels": {"remote-agents.active": "true"}}}
    status, why = as_controlplane("PATCH", mine, label)
    check("o control plane muda o próprio rótulo", status == 200, why)
    for what, pod, patch in (("a imagem", mine, {"spec": {"containers": image}}),
                             ("outro rótulo", mine, {"metadata": {"labels": {"app": "relay"}}}),
                             ("uma anotação", mine, {"metadata": {"annotations": {"x": "y"}}}),
                             ("outro rótulo no Relay", relay, {"metadata": {"labels": {"x": "y"}}}),
                             ("o rótulo da interface", web, label)):
        status, why = as_controlplane("PATCH", pod, patch)
        check(f"o cluster recusa {what}", status in (403, 422) and "o control plane" in why, (status, why))
    check("o cluster recusa apagar um pod", as_controlplane("DELETE", relay)[0] == 403)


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
    restarts = lambda: pods()[mine]["status"]["containerStatuses"][0]["restartCount"]
    started = restarts()
    route = lambda app: kubectl("-n", "ra-test", "patch", "service", "postgres", "-p", json.dumps({"spec": {"selector": {"app": app}}}))
    with Downtime() as down:
        route("ninguem")
        kubectl("-n", "ra-test", "exec", "deploy/postgres", "--", "sh", "-c", "kill -INT 1")
        wait("sem o banco, a ativa sai da vez", lambda: restarts() > started, timeout=60)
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
