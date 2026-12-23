"""O ensaio da atualização, dos dois lados dela (test-upgrade.sh).

before: na versão publicada, deixa uma sandbox ligada com uma sessão e outra
suspensa, com um arquivo, num blueprint construído.
after: na versão nova, confere o que ficou de antes e, no mesmo cluster, a rede
por blueprint, o teste de uma versão e a recuperação do disco do registry."""
import json
import os
import pathlib
import subprocess
import sys
import time
import traceback
import urllib.error
import urllib.parse

from kube import call, cookies, fail, in_state, kubectl, login, sandbox, wait

STATE = pathlib.Path(os.environ["RA_TEST_STATE"])
MIGRATIONS = pathlib.Path(__file__).parents[2] / "internal/controlplane/pgstore/migrations"
REGISTRY = ("-n", "ra-control")
BUILDS = ("-n", "ra-exec", "get", "pods", "-l", "remote-agents.build", "-o", "name")
# Só desta imagem: é o que a coleta do registry precisa devolver.
BALLAST_MB = 64


def expect(what, ok, detail=""):
    if not ok:
        fail(f"{what}: {detail}")
    print("ok:", what, flush=True)


def out(*args):
    done = kubectl(*args)
    if done.returncode:
        fail(f"kubectl {' '.join(args)}: {done.stderr}")
    return done.stdout.strip()


def inside(sid, script):
    """Roda na sandbox, como o agente."""
    return kubectl("-n", "ra-exec", "exec", f"ra-{sid}-0", "-c", "agentd", "--", "sh", "-c", script)


def reach(sid, host):
    """O que o proxy de saída responde à sandbox: 200 abre, 403 recusa."""
    return inside(sid, f"curl -sS -m 10 -o /dev/null -w '%{{http_connect}}' -x http://egress.ra-control.svc:3128 https://{host}/").stdout


def create(blueprint, what):
    sid = call("POST", "/api/v1/sandboxes", {"blueprint": blueprint})["id"]
    wait(what, lambda: in_state(sid, "running"), 300)
    return sid


def suspend(sid):
    call("POST", f"/api/v1/sandboxes/{sid}/suspend", {})
    wait("suspensa", lambda: in_state(sid, "suspended"))


def resume(sid, what):
    call("POST", f"/api/v1/sandboxes/{sid}/resume", {})
    wait(what, lambda: in_state(sid, "running"), 300)


def pod_uid(sid):
    return out("-n", "ra-exec", "get", "pod", f"ra-{sid}-0", "-o", "jsonpath={.metadata.uid}")


def image(sid):
    return out("-n", "ra-exec", "get", "statefulset", f"ra-{sid}", "-o", "jsonpath={.spec.template.spec.containers[0].image}")


def migrations():
    return int(out("-n", "ra-test", "exec", "deploy/postgres", "--", "psql", "-U", "postgres", "-tAc", "select count(*) from schema_migrations"))


def blueprint():
    return call("GET", "/api/v1/blueprints/acme")


def save(run=None, checks=()):
    """Salva uma versão do blueprint: com um passo do Dockerfile ou, sem ele, na imagem base."""
    current = blueprint()
    ours = {"agent": "claude"} | ({"checks": list(checks)} if checks else {})  # a 0.1.0 recusa o campo
    file = {"name": "Acme", "hostRequirements": {"memory": "1gb"}, "customizations": {"remote-agents": ours}}
    if run:
        file["build"] = {"dockerfile": "Dockerfile"}
    dockerfile = f"FROM {current['baseImage']}\nRUN {run}\n" if run else ""
    body = {"devcontainer": json.dumps(file), "dockerfile": dockerfile, "baseVersion": current["latestVersion"]}
    return call("PUT", "/api/v1/blueprints/acme", body)["version"]["version"]


def content(mark):
    """O passo que dá à imagem uma marca e um peso só dela."""
    return f"echo {mark} > /home/dev/marca && head -c {BALLAST_MB}M /dev/urandom > /home/dev/lastro"


def ended(version, *states):
    """A versão, se ela já chegou a um dos estados; termina o teste se chegou a outro final."""
    v = blueprint()["versions"][0]
    if v["version"] == version and v["status"] in ("ready", "failed", "rejected", "blocked") and v["status"] not in states:
        fail(f"a versão {version} ficou {v['status']}: {v.get('log', '')[-1500:]} {call('GET', '/api/v1/blueprints/acme')['versions'][:2]}")
    return v["status"] in states and v


def before():
    login()
    cookies.save(ignore_discard=True)
    working = create("linux-claude", "sandbox ligada, na versão publicada")
    call("POST", f"/api/v1/sandboxes/{working}/sessions", {"name": "trabalho"})
    wait("sessão aberta", lambda: any(x["name"] == "trabalho" for x in sandbox(working)["sessions"]))
    expect("a sandbox tem rede", reach(working, "github.com") == "200")

    # A 0.1.0 perde a construção que ainda roda quando o cluster mede o disco dela.
    for _ in range(3):
        v = save(content("antes"))
        if wait("construção na versão publicada", lambda: ended(v, "ready", "failed"), 900)["status"] == "ready":
            break
    expect("blueprint construído na versão publicada", blueprint()["version"] == v)
    paused = create("acme", "sandbox do blueprint construído")
    expect("arquivo no workspace", inside(paused, "echo guardado > ~/workspace/nota").returncode == 0)
    suspend(paused)
    STATE.write_text(json.dumps({"me": call("GET", "/api/v1/me")["id"], "working": working, "pod": pod_uid(working),
                                 "paused": paused, "image": image(paused), "migrations": migrations()}))


def after():
    cookies.load(ignore_discard=True)
    old = json.loads(STATE.read_text())
    upgraded(old)
    network(old)
    tested_versions()
    recovered_disk(old)


def upgraded(old):
    want = len(list(MIGRATIONS.glob("*.sql")))
    expect("migrações aplicadas", old["migrations"] < migrations() == want, f"de {old['migrations']} para {migrations()}, de {want}")
    expect("a pessoa continua conectada", call("GET", "/api/v1/me")["id"] == old["me"])
    wait("a sandbox ligada reconecta", lambda: in_state(old["working"], "running"))
    expect("sem reiniciar", pod_uid(old["working"]) == old["pod"])
    expect("com a sessão aberta", any(x["name"] == "trabalho" for x in sandbox(old["working"])["sessions"]))
    wait("e com rede", lambda: reach(old["working"], "github.com") == "200", 60)
    resume(old["paused"], "a suspensa retoma")
    note = inside(old["paused"], "cat ~/workspace/nota /home/dev/marca").stdout.split()
    expect("com o arquivo e a imagem com que nasceu", note == ["guardado", "antes"] and image(old["paused"]) == old["image"], f"{note} {image(old['paused'])}")
    fresh = create("linux-claude", "uma sandbox nova abre")
    expect("com a imagem nova", image(fresh).split("@")[0].endswith("/sandbox:dev"), image(fresh))
    call("DELETE", f"/api/v1/sandboxes/{fresh}")
    wait("e é apagada", lambda: sandbox(fresh) is None)


def network(old):
    """Um blueprint restrito só alcança a lista dele, também na sandbox que já existia."""
    restricted, free = old["paused"], old["working"]
    expect("antes da lista, a sandbox alcança o github.com", reach(restricted, "github.com") == "200")

    def restrict():  # a primeira lista espera a plataforma reconhecer o tráfego de alguma sandbox
        reach(restricted, "github.com")
        try:
            return call("PUT", "/api/v1/blueprints/acme/network", {"hosts": ["pypi.org"], "revision": 0})
        except urllib.error.HTTPError as err:
            if err.code != 409:
                raise
            time.sleep(2)

    wait("a origem do tráfego é reconhecida no cluster", restrict, 90)
    wait("o blueprint restrito perde o github.com", lambda: reach(restricted, "github.com") == "403", 60)
    expect("e alcança o destino da lista", reach(restricted, "pypi.org") == "200")
    expect("o outro blueprint não muda", reach(free, "github.com") == reach(free, "pypi.org") == "200")
    # O proxy só vale se não houver outro caminho: é a NetworkPolicy, que o kind aplica.
    direct = kubectl("-n", "ra-control", "exec", "deploy/web", "--", "nc", "-z", "-w", "4", "1.1.1.1", "443")
    expect("a internet abre sem o proxy fora das sandboxes (controle)", direct.returncode == 0, direct.stderr)
    code = inside(restricted, "curl -s -m 5 -o /dev/null --noproxy '*' https://1.1.1.1/").returncode
    expect("e não abre numa sandbox", code in (7, 28), f"curl {code}")


def statefulsets():
    return set(out("-n", "ra-exec", "get", "statefulsets", "-o", "name").split())


def tested_versions():
    """Uma versão só vale depois do teste; a que falha ou é cancelada nunca vale."""
    call("PUT", "/api/v1/blueprints/acme/upkeep", {"test": True})
    known, valid = statefulsets(), blueprint()["version"]
    seen, trials = set(), set()
    tested = save(content("depois"), ["grep -qx depois /home/dev/marca"])

    def passed():
        b = blueprint()
        status = b["versions"][0]["status"]
        seen.add(status)
        if status != "ready" and b["version"] != valid:
            fail(f"a versão {b['version']} valeu com a nova em {status}")
        trials.update(statefulsets() - known)
        return ended(tested, "ready")

    wait("a versão nova passa no teste e só então vale", passed, 900)
    expect("numa sandbox de teste do cluster", len(trials) == 1 and "testing" in seen, f"{trials} {seen}")
    expect("e é a versão em vigor", blueprint()["version"] == tested)
    wait("a sandbox de teste é apagada", lambda: statefulsets() <= known)

    refused = save(checks=["false"])
    wait("a versão que falha no teste é recusada", lambda: ended(refused, "rejected"), 300)
    expect("e a anterior continua valendo", blueprint()["version"] == tested)

    canceled = save("sleep 1500")
    wait("a construção começa", lambda: (pod := out(*BUILDS)) and "RUN sleep" in kubectl("-n", "ra-exec", "logs", pod, "-c", "build").stdout, 300)
    # O cluster mede o disco a cada minuto, mais ou menos, e despeja quem passa do limite.
    time.sleep(90)
    expect("ela tem o disco de que precisa", out(*BUILDS), blueprint()["versions"][0].get("log", "")[-300:])
    run = call("GET", "/api/v1/blueprints/acme/runs")["results"][0]
    call("DELETE", f"/api/v1/blueprints/acme/runs/{run['id']}")
    wait("cancelar encerra o pod da construção", lambda: not out(*BUILDS), 60)
    expect("e a versão não vale", ended(canceled, "failed") and blueprint()["version"] == tested)


def disk_mb():
    return int(out(*REGISTRY, "exec", "deploy/registry", "-c", "registry", "--", "du", "-sm", "/var/lib/registry").split()[0])


def cleanup():
    return call("GET", "/api/v1/image-cleanup")


def recovered_disk(old):
    """O registry para, coleta e volta; a imagem em uso por digest continua lá."""
    using = create("acme", "sandbox com a imagem nova do blueprint")
    ref = image(using)
    expect("a imagem é usada pelo digest", "@sha256:" in ref, ref)
    suspend(using)
    call("DELETE", f"/api/v1/sandboxes/{old['paused']}")
    wait("a sandbox da imagem antiga é apagada", lambda: sandbox(old["paused"]) is None)

    call("PUT", "/api/v1/image-cleanup", {"mode": "report"})
    unused = old["image"].split("@")[0]
    wait("a imagem antiga aparece sem uso", lambda: any(x["ref"].split("@")[0] == unused for x in cleanup()["leftovers"]), 90)
    leftovers = [x["ref"] for x in cleanup()["leftovers"]]
    expect("e a em uso, não", not any(x.split("@")[0] == ref.split("@")[0] for x in leftovers), leftovers)
    call("DELETE", "/api/v1/image-cleanup/leftovers?" + urllib.parse.urlencode({"ref": next(x for x in leftovers if x.split("@")[0] == unused)}))
    size, pod = disk_mb(), out(*REGISTRY, "get", "pods", "-l", "app=registry", "-o", "name")
    expect("apagar não devolve o disco sozinho", cleanup()["disk"]["pending"], cleanup()["disk"])

    watch = subprocess.Popen(["kubectl", *REGISTRY, "get", "deploy", "registry", "-w", "-o", 'jsonpath={.spec.replicas}/{.status.replicas}{"\\n"}'],
                             stdout=subprocess.PIPE, text=True)
    call("POST", "/api/v1/image-cleanup/compact")
    wait("o registry para, coleta e volta", lambda: cleanup()["disk"].get("lastAt") or cleanup()["disk"].get("error"), 300)
    watch.terminate()
    replicas, disk = watch.communicate()[0].split(), cleanup()["disk"]
    expect("as réplicas foram a zero", any(x in ("0/", "0/0") for x in replicas), replicas)
    expect("a plataforma viu o disco voltar", not any(disk.get(x) for x in ("error", "doubt", "stoppedAt", "pending")), disk)
    out(*REGISTRY, "rollout", "status", "deploy/registry", "--timeout=60s")
    expect("num pod novo", out(*REGISTRY, "get", "pods", "-l", "app=registry", "-o", "name") != pod)
    log = out(*REGISTRY, "logs", "deploy/registry", "-c", "compact")
    expect("a coleta terminou bem", "coleta concluída" in log, log)
    now = disk_mb()
    expect("o disco voltou", size - now >= BALLAST_MB, f"de {size} para {now} MB")
    print(f"o registry foi de {size} para {now} MB", flush=True)
    expect("a sandbox ligada nem percebeu", in_state(old["working"], "running") and pod_uid(old["working"]) == old["pod"])

    # Sem a cópia do nó, retomar precisa baixar do registry pelo digest.
    node = ("docker", "exec", os.environ["RA_TEST_NODE"], "crictl")
    subprocess.run([*node, "rmi", ref], check=True, capture_output=True)
    digest = ref.split("@")[1]
    expect("o nó já não tem a imagem", digest not in subprocess.run([*node, "images", "-o", "json"], check=True, capture_output=True, text=True).stdout)
    resume(using, "a suspensa retoma com a imagem do registry")
    expect("com o conteúdo dela", inside(using, "cat /home/dev/marca").stdout.strip() == "depois")

    # Dois registries no mesmo volume: o cadeado impede a coleta com o outro no ar.
    first = out(*REGISTRY, "get", "pods", "-l", "app=registry", "-o", "name")
    out(*REGISTRY, "scale", "deploy/registry", "--replicas=2")

    def second():
        pods = [p for p in out(*REGISTRY, "get", "pods", "-l", "app=registry", "-o", "name").split() if p != first]
        return pods and "o volume está em uso" in kubectl(*REGISTRY, "logs", pods[0], "-c", "compact").stdout

    wait("um segundo registry não coleta com o primeiro no ar", second, 90)
    out(*REGISTRY, "scale", "deploy/registry", "--replicas=1")


try:
    {"before": before, "after": after}[sys.argv[1]]()
except urllib.error.HTTPError as err:
    fail(f"{err.url}: {err.code} {err.read().decode()[:600]}")
except Exception:
    fail(traceback.format_exc())
