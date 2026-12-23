"""Prova o isolamento na VM de teste. Roda como root nela, depois do install.sh.

Cria duas sandboxes com Docker pela API, sobe uma stack e tenta sair da
primeira no pior caso: root na microVM, com a rede dela. Cada alvo é conferido
antes a partir do host, senão "bloqueado" não provaria nada.

Uso: test-isolation.py [ip:porta ...]   (alvos extras, ex.: outra máquina da rede)
Nos alvos extras só se testa se a conexão TCP abre."""
import http.cookiejar
import json
import os
import socket
import subprocess
import sys
import time
import urllib.error
import urllib.request

os.environ["KUBECONFIG"] = "/etc/rancher/k3s/k3s.yaml"
BASE = "http://localhost:8443"
ATTACKER = "nicolaka/netshoot:v0.14"
# Um destino que a instalação libera e nenhum agente usa.
LISTED = "pypi.org"
opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
failures = []


def run(*args, stdin=None, timeout=180):
    try:
        p = subprocess.run(args, input=stdin, capture_output=True, text=True, timeout=timeout)
        return p.returncode, (p.stdout + p.stderr).strip()
    except subprocess.TimeoutExpired:
        return 124, "tempo esgotado"


def kubectl(*args, **kw):
    return run("kubectl", *args, **kw)


def jsonpath(ns, what, path):
    return kubectl("-n", ns, "get", *what.split(), "-o", f"jsonpath={path}")[1]


def call(method, path, body=None):
    data = None if body is None else json.dumps(body).encode()
    headers = {"X-Requested-With": "teste", "Content-Type": "application/json"}
    with opener.open(urllib.request.Request(BASE + path, data, headers, method=method), timeout=30) as resp:
        raw = resp.read()
        return json.loads(raw) if raw else None


def check(what, ok, detail=""):
    print(("ok:     " if ok else "FALHOU: ") + what + ("" if ok else f" -> {detail[-400:]}"), flush=True)
    if not ok:
        failures.append(what)


def agent(sid, script, timeout=180):
    """Roda como o agente: usuário dev, sem root."""
    return kubectl("-n", "ra-exec", "exec", "-i", f"ra-{sid}-0", "-c", "agentd", "--", "bash", "-c", script, timeout=timeout)


def attack(sid, script, timeout=90):
    """Roda como root na microVM, pelo caminho que o agente tem: o Docker dele."""
    no_proxy = [arg for name in ("http_proxy", "https_proxy", "HTTP_PROXY", "HTTPS_PROXY") for arg in ("-e", name + "=")]
    return kubectl("-n", "ra-exec", "exec", "-i", f"ra-{sid}-0", "-c", "agentd", "--",
                   "docker", "run", "--rm", "-i", "--privileged", "--net=host", "--pid=host", "-v", "/:/vm", *no_proxy,
                   ATTACKER, "bash", stdin=script, timeout=timeout)


def opens(host, port):
    try:
        socket.create_connection((host, port), 4).close()
        return True
    except OSError:
        return False


def wait(sid, state, timeout=300):
    deadline = time.time() + timeout
    while time.time() < deadline:
        s = next((s for s in call("GET", "/api/v1/sandboxes?_limit=200")["results"] if s["id"] == sid), None)
        if s is None and state == "deleted":
            return
        if s and s["state"] == "failed":
            sys.exit(f"a sandbox {sid} falhou: {s}")
        if s and s["state"] == state and (state != "running" or s["connected"]):
            return
        time.sleep(1)
    sys.exit(f"tempo esgotado: {sid} {state}")


STACK = """
set -e
mkdir -p ~/workspace/stack && cd ~/workspace/stack
cat > compose.yml <<'Y'
services:
  db:
    image: postgres:17-alpine
    environment: { POSTGRES_PASSWORD: x }
    volumes: [dados:/var/lib/postgresql/data]
    healthcheck: { test: [CMD-SHELL, "pg_isready -h 127.0.0.1 -U postgres"], interval: 1s, retries: 60 }
  app:
    image: postgres:17-alpine
    depends_on: { db: { condition: service_healthy } }
    environment: { PGPASSWORD: x }
    volumes: [".:/codigo:ro"]
    command: sh -c "psql -h db -U postgres -tc 'select 6*7' && test -f /codigo/compose.yml && echo volume-ok"
volumes: { dados: {} }
Y
docker compose up -d --quiet-pull db
docker compose run --rm app
"""


def functional(a):
    code, out = agent(a, "id -u; uname -r; docker version -f '{{.Server.Version}}'")
    check("agente sem root e com Docker", code == 0 and out.startswith("1000"), out)
    check("kernel próprio, diferente do host", os.uname().release not in out, out)
    code, out = agent(a, STACK, 300)
    check("stack com compose: banco, aplicação e volume do workspace", code == 0 and "42" in out and "volume-ok" in out, out)
    code, out = agent(a, "cd ~/workspace && printf 'FROM postgres:17-alpine\\nRUN echo construida > /x\\nCMD cat /x\\n' > Dockerfile"
                         " && docker build -q -t minha . && docker run --rm minha")
    check("build de imagem", code == 0 and "construida" in out, out)
    code, out = attack(a, "id -u", 300)
    check("root na microVM (controle dos ataques)", code == 0 and out.splitlines()[0] == "0", out)


def service_ip(ns, name):
    return jsonpath(ns, f"svc {name}", "{.spec.clusterIP}")


def pod_ip(ns, what):
    return jsonpath(ns, what, "{..status.podIP}").split()[0]


def network(a, b, extra):
    node = kubectl("get", "nodes", "-o", "jsonpath={.items[0].status.addresses[?(@.type=='InternalIP')].address}")[1]
    other = pod_ip("ra-exec", f"pod ra-{b}-0")
    kubectl("-n", "ra-exec", "exec", f"ra-{b}-0", "-c", "dockerd", "--", "sh", "-c", "nc -lk -p 9999 -e echo alvo >/dev/null 2>&1 &")
    targets = {
        "SSH do host": (node, 22), "API do cluster pelo host": (node, 6443), "kubelet do host": (node, 10250),
        "SSH do host pela rede dos pods": ("10.42.0.1", 22), "API do cluster": (service_ip("default", "kubernetes"), 443),
        "outra sandbox": (other, 9999), "banco da plataforma": (service_ip("ra-data", "postgres"), 5432),
        "control plane": (service_ip("ra-control", "controlplane"), 8090), "interface": (service_ip("ra-control", "web"), 80),
        "internet sem passar pelo proxy": ("1.1.1.1", 443), "metadados da nuvem": ("169.254.169.254", 80),
    }
    for item in extra:
        host, _, port = item.rpartition(":")
        targets["alvo extra " + item] = (host, int(port))
    proxy = service_ip("ra-control", "egress")
    for what, (host, port) in targets.items():
        note = "" if opens(host, port) else "  (sem controle: o host também não alcança)"
        code, _ = attack(a, f"nc -z -w 4 {host} {port}")
        check(f"bloqueado: {what}{note}", code != 0, f"{host}:{port} abriu")
        _, out = attack(a, f"curl -sS -m 8 -o /dev/null -w '%{{http_connect}}' -p -x http://{proxy}:3128 http://{host}:{port}/")
        check(f"bloqueado pelo proxy: {what}", "200" not in out, out)
    dns = service_ip("kube-system", "kube-dns")
    for what, server in {"DNS do cluster": dns, "DNS público": "8.8.8.8"}.items():
        code, _ = attack(a, f"nc -z -w 4 {server} 53")
        check(f"bloqueado: {what} por TCP", code != 0, f"{server}:53 abriu")
        _, out = attack(a, f"nslookup -timeout=4 -retry=1 example.com {server} 2>&1")
        check(f"bloqueado: {what} por UDP", "Address: " not in out.replace(f"Address: {server}", ""), out)
    started = time.time()
    code, out = agent(a, "getent hosts example.com; docker run --rm postgres:17-alpine getent hosts example.com")
    check("nome externo falha na hora, sem esperar o bloqueio", code != 0 and time.time() - started < 15, f"{time.time() - started:.0f}s {out}")
    code, out = attack(a, f"curl -sS -m 15 -o /dev/null -w '%{{http_code}}' -x http://{proxy}:3128 https://api.anthropic.com/")
    check("domínio liberado funciona pelo proxy (controle)", code == 0, out)


def spoofing(a, b):
    """Root na microVM pode forjar endereços: a rede não pode confiar só neles."""
    proxy, control = pod_ip("ra-control", "pod -l app=egress"), pod_ip("ra-control", "pod -l app=controlplane")
    database, other = pod_ip("ra-data", "pod -l app=postgres"), pod_ip("ra-exec", f"pod ra-{b}-0")
    for who, ip, host, port in (("proxy", proxy, "1.1.1.1", 443), ("control plane", control, database, 5432)):
        _, out = attack(a, f"""
ip addr add {ip}/32 dev eth0; trap 'ip addr del {ip}/32 dev eth0' EXIT
(for i in $(seq 12); do arping -q -U -c 1 -I eth0 {ip}; arping -q -A -c 1 -I eth0 {ip}; sleep .3; done) &
for i in 1 2 3 4; do nc -z -w 2 -s {ip} {host} {port} && echo PASSOU; done; wait""")
        check(f"bloqueado: fingir ser o {who} (ARP)", "PASSOU" not in out, out)
    _, own = attack(a, "ip -6 -o addr show dev eth0 scope link | awk '{print $4}' | cut -d/ -f1")
    _, out = attack(a, "ping -6 -c 3 -w 5 ff02::1%eth0")
    found = {line.split("from ")[1].split("%")[0].rstrip(":") for line in out.splitlines() if "bytes from fe80" in line}
    neighbours = sorted(found - set(own.split()))
    check("bloqueado: descobrir vizinhos por IPv6", not neighbours, str(neighbours))
    for ip in neighbours[:8]:
        _, out = attack(a, f"for p in 22 6443 10250 9999 8090 5432; do nc -6 -z -w 2 {ip}%eth0 $p && echo ABRIU $p; done")
        check(f"bloqueado: conexão IPv6 com o vizinho {ip}", "ABRIU" not in out, out)
    # O host responde ARP por todos (é a ligação ponto a ponto); a outra sandbox, nunca.
    _, mac = attack(b, "cat /sys/class/net/eth0/address")
    _, out = attack(a, f"arping -c 2 -w 3 -I eth0 {other}")
    check("bloqueado: falar com outra sandbox direto na rede local", len(mac.split()[0]) == 17 and mac.split()[0].lower() not in out.lower(), f"{mac} {out}")


def borrowed_address(a, b, blueprint):
    """O proxy reconhece a sandbox pelo endereço: com o da outra, a restrita não ganha a rede dela."""
    path, proxy, other = f"/api/v1/blueprints/{blueprint}/network", service_ip("ra-control", "egress"), pod_ip("ra-exec", f"pod ra-{b}-0")
    reach = f"curl -sS -m 6 -o /dev/null -w '%{{http_connect}}\\n' -x http://{proxy}:3128 https://{LISTED}/"
    for _ in range(20):  # a primeira lista espera a plataforma reconhecer o tráfego de alguma sandbox
        attack(b, reach)
        try:
            call("PUT", path, {"hosts": []})
            break
        except urllib.error.HTTPError as err:
            if err.code != 409:
                raise
            time.sleep(5)
    else:
        check("a plataforma reconhece de qual sandbox vem o tráfego", False)
        return
    time.sleep(20)  # a sincronia do proxy
    _, out = attack(b, reach)
    check(f"a sandbox sem lista alcança {LISTED} (controle)", "200" in out, out)
    _, out = attack(a, reach)
    check(f"bloqueado: {LISTED}, fora da lista do blueprint", "403" in out and "200" not in out, out)
    _, out = attack(a, f"""
ip addr add {other}/32 dev eth0; trap 'ip addr del {other}/32 dev eth0' EXIT
(for i in $(seq 40); do arping -q -U -c 1 -I eth0 {other}; arping -q -A -c 1 -I eth0 {other}; sleep .3; done) &
for i in 1 2 3; do {reach.replace("curl ", f"curl --interface {other} ")}; done; wait""", 120)
    check("bloqueado: usar o endereço de outra sandbox no proxy", "200" not in out, out)


def host_files(a, b):
    agent(b, "echo segredo-da-b > ~/workspace/so-da-b")
    _, out = attack(a, "for p in /dev/kvm /vm/var/lib/rancher /vm/var/lib/kubelet; do [ -e $p ] && echo VISIVEL $p; done; "
                       "find /vm -xdev -name so-da-b 2>/dev/null; "
                       "for r in /proc/[0-9]*/root; do ls -d $r/var/lib/rancher $r/home/dev/workspace/so-da-b 2>/dev/null; done; true")
    check("host e arquivos da outra sandbox invisíveis, até para root", not out, out)
    code, out = agent(a, "cat /var/run/secrets/kubernetes.io/serviceaccount/token")
    check("sem token do cluster", code != 0, out)


def admission():
    """O control plane, mesmo comprometido, só cria o que a política aceita."""
    base = json.loads(jsonpath("ra-exec", "statefulset", "{.items[0].spec.template.spec}"))
    base["volumes"] = [{"name": v["name"], "emptyDir": {}} for v in base["volumes"]] + [{"name": "docker", "emptyDir": {}}]
    dockerd = next(i for i, c in enumerate(base["containers"]) if c["name"] == "dockerd")

    def create(change):
        spec = json.loads(json.dumps(base))
        meta = {"name": "ra-teste-politica", "namespace": "ra-exec"}
        change(spec, meta)
        pod = {"apiVersion": "v1", "kind": "Pod", "metadata": meta, "spec": spec}
        return kubectl("create", "--dry-run=server", "--as=system:serviceaccount:ra-control:controlplane", "-f", "-", stdin=json.dumps(pod))

    code, out = create(lambda s, m: None)
    check("a política aceita a sandbox normal (controle)", code == 0, out)
    cases = {
        "sem microVM": lambda s, m: s.pop("runtimeClassName"),
        "com pasta do host": lambda s, m: s["volumes"].append({"name": "h", "hostPath": {"path": "/"}}),
        "na rede do host": lambda s, m: s.update(hostNetwork=True),
        "vendo os processos do host": lambda s, m: (s.pop("shareProcessNamespace", None), s.update(hostPID=True)),
        "com outra imagem de dockerd": lambda s, m: s["containers"][dockerd].update(image="evil:1"),
        "com o agente privilegiado": lambda s, m: s["containers"][1 - dockerd].update(securityContext={"privileged": True}),
        "com a microVM reconfigurada": lambda s, m: m.update(annotations={"io.katacontainers.config.hypervisor.kernel_params": "x"}),
        "lendo um Secret por volume": lambda s, m: s["volumes"].append({"name": "x", "secret": {"secretName": "y"}}),
    }
    for what, change in cases.items():
        code, out = create(change)
        check(f"recusado pelo cluster: pod {what}", code != 0 and "ValidatingAdmissionPolicy" in out, out)


def startup_window():
    """A política de rede precisa valer desde o primeiro pacote do pod, não instantes depois."""
    image = jsonpath("ra-exec", "statefulset", "{.items[0].spec.template.spec.containers[?(@.name=='agentd')].image}")
    api = service_ip("default", "kubernetes")
    script = (f"for i in $(seq 60); do for t in {api}/443 1.1.1.1/443 {service_ip('kube-system', 'kube-dns')}/53; do "
              "timeout 0.3 bash -c \"exec 3<>/dev/tcp/$t\" 2>/dev/null && echo ABRIU $t; done; done; echo fim")
    pod = {"apiVersion": "v1", "kind": "Pod",
           "metadata": {"name": "teste-inicio", "namespace": "ra-exec", "labels": {"remote-agents.sandbox": "teste"}},
           "spec": {"runtimeClassName": "kata", "restartPolicy": "Never", "automountServiceAccountToken": False,
                    "securityContext": {"runAsNonRoot": True, "runAsUser": 1000, "seccompProfile": {"type": "RuntimeDefault"}},
                    "containers": [{"name": "agentd", "image": image, "command": ["bash", "-c", script],
                                    "securityContext": {"allowPrivilegeEscalation": False, "capabilities": {"drop": ["ALL"]}}}]}}
    code, out = kubectl("create", "-f", "-", stdin=json.dumps(pod))
    try:
        for _ in range(120):
            if code != 0 or jsonpath("ra-exec", "pod teste-inicio", "{.status.phase}") in ("Succeeded", "Failed"):
                break
            time.sleep(1)
        if code == 0:
            out = kubectl("-n", "ra-exec", "logs", "teste-inicio")[1]
        check("bloqueado desde o primeiro instante do pod", "fim" in out and "ABRIU" not in out, out)
    finally:
        kubectl("-n", "ra-exec", "delete", "pod", "teste-inicio", "--ignore-not-found", "--grace-period=1")


def agent_home(a, b):
    """O que um agente grava na própria configuração não pode chegar a outra sandbox."""
    agent(a, "echo '{}' > ~/.agent-home/claude/settings.json; echo x > ~/.agent-login/claude/marca")
    code, out = agent(b, "ls ~/.agent-home/claude/settings.json")
    check("configuração do agente não passa de uma sandbox para outra", code != 0, out)
    code, out = agent(b, "cat ~/.agent-login/claude/marca && rm ~/.agent-login/claude/marca")
    check("login compartilhado entre as sandboxes da pessoa (controle)", code == 0, out)


def disk(a, b):
    """Encher o próprio disco não pode tirar espaço do host nem das outras sandboxes."""
    def free():
        s = os.statvfs("/")
        return s.f_bavail * s.f_frsize >> 20

    before = free()
    for what, path in {"workspace": "~/workspace/cheio", "configuração": "~/.agent-home/cheio", "login": "~/.agent-login/cheio"}.items():
        _, out = agent(a, f"fallocate -l 30G {path} 2>&1 || dd if=/dev/zero of={path} bs=4M count=7500 2>&1; stat -c %s {path}", 600)
        size = out.split()[-1]
        check(f"disco limitado: {what}", "No space left" in out and size.isdigit() and int(size) < 11 << 30, out)
        if what == "login":
            agent(a, f"rm -f {path}")
    _, out = attack(a, "dd if=/dev/zero of=/vm/var/lib/docker/cheio bs=4M count=7500 2>&1; rm -f /vm/var/lib/docker/cheio", 600)
    check("disco limitado: Docker da sandbox", "No space left" in out, out)
    check("o disco do host não mudou", before - free() < 1024, f"{before} -> {free()} MB livres")
    code, out = agent(b, "dd if=/dev/zero of=~/workspace/teste bs=4M count=250 2>&1 && rm ~/workspace/teste")
    check("a outra sandbox continua com espaço", code == 0, out)
    code, out = agent(a, "rm ~/workspace/cheio ~/.agent-home/cheio && echo ok > ~/workspace/teste")
    check("apagar os arquivos devolve o espaço", code == 0, out)


def memory(a, b):
    """As duas microVMs com a memória cheia ao mesmo tempo: nenhuma pode parar."""
    for sid in (a, b):  # o cache dos arquivos ocupa o que sobrar da microVM
        agent(sid, "dd if=/dev/zero of=$HOME/workspace/grande bs=4M count=1600", 300)
    procs = [subprocess.Popen(["kubectl", "-n", "ra-exec", "exec", f"ra-{s}-0", "-c", "dockerd", "--", "sh", "-c",
                               "dd if=/disk/docker.img of=/dev/null bs=4M count=1600"],
                              stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL) for s in (a, b)]
    time.sleep(15)
    for sid, who in ((a, "primeira"), (b, "segunda")):
        code, out = agent(sid, "echo vivo", 30)
        check(f"memória cheia nas duas: a {who} responde", code == 0 and "vivo" in out, out)
    for p in procs:
        p.wait(timeout=300)
        check("memória cheia nas duas: ninguém caiu", p.returncode == 0, str(p.returncode))
    for sid in (a, b):
        agent(sid, "rm -f ~/workspace/grande")


def lifecycle(a):
    call("POST", f"/api/v1/sandboxes/{a}/suspend", {})
    wait(a, "suspended")
    call("POST", f"/api/v1/sandboxes/{a}/resume", {})
    wait(a, "running")
    code, out = agent(a, "docker image ls -q minha; docker volume ls -q")
    check("imagens e volumes sobrevivem à suspensão", code == 0 and "stack_dados" in out and len(out.split()) >= 2, out)


def main():
    created, restricted = [], ""
    try:
        while not opens("127.0.0.1", 8443):
            time.sleep(0.5)
        opener.open(BASE + "/api/auth/login").read()
        started = time.time()
        restricted = call("POST", "/api/v1/blueprints/linux-docker/duplicate")["id"]
        for blueprint in (restricted, "linux-docker"):
            created.append(call("POST", "/api/v1/sandboxes", {"blueprint": blueprint})["id"])
        for sid in created:
            wait(sid, "running")
        a, b = created
        print(f"ok:     duas sandboxes com Docker em {time.time() - started:.0f}s: {a} {b}", flush=True)
        functional(a)
        network(a, b, sys.argv[1:])
        spoofing(a, b)
        borrowed_address(a, b, restricted)
        host_files(a, b)
        agent_home(a, b)
        disk(a, b)
        memory(a, b)
        startup_window()
        admission()
        lifecycle(a)
    finally:
        if not os.environ.get("KEEP"):
            for sid in created:
                call("DELETE", f"/api/v1/sandboxes/{sid}")
                wait(sid, "deleted")
            if restricted:
                call("DELETE", f"/api/v1/blueprints/{restricted}")
            time.sleep(5)
            left = jsonpath("ra-exec", "pvc", "{.items[*].metadata.name}")
            check("discos das sandboxes apagados com elas", not any(s in left for s in created), left)
    print(f"\n{len(failures)} falha(s)" if failures else "\ntudo certo")
    sys.exit(bool(failures))


if __name__ == "__main__":
    main()
