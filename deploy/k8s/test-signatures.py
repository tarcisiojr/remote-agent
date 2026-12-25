"""O que o cluster aceita e recusa com imageSignatures ligado, e o que continua de pé
quando o Kyverno ou as chaves do Sigstore não respondem."""
import base64
import hashlib
import json
import os
import pathlib
import subprocess
import tarfile
import time
import urllib.error
import urllib.request

from kube import fail, kubectl, wait
from sigstore import BUNDLE, SIGNED, Key, Sigstore, sign_with_key

DIR = pathlib.Path(os.environ["RA_TEST_DIR"])
REGISTRY = os.environ["RA_TEST_REGISTRY"]
BUSYBOX = os.environ["RA_TEST_BUSYBOX"]
PUSH = "http://127.0.0.1:15001"
IMAGE_TYPE = "application/vnd.oci.image.manifest.v1+json"
INDEX_TYPE = "application/vnd.oci.image.index.v1+json"
WORKFLOW = "https://github.com/acme/remote-agents/.github/workflows/release.yml@refs/tags/v1.0.0"
PLATFORM = "remote-agents/platform"
OUTSIDE = "imagens de fora da plataforma"
UNPROVEN = "sem a assinatura esperada"
SILENT = "failed calling webhook"
KYVERNO = ("-n", "kyverno")
CONTROLLER = "deploy/kyverno-admission-controller"


# --- cluster

def must(*args, stdin=None):
    out = kubectl(*args, stdin=stdin)
    if out.returncode:
        fail(f"kubectl {' '.join(args)}: {out.stderr}")
    return out.stdout


def apply(*objects):
    must("apply", "-f", "-", stdin="\n---\n".join(map(json.dumps, objects)))


def helm(*args):
    return subprocess.run(["helm", *args], capture_output=True, text=True)


def pod(image, ns="ra-control", name="teste", **extra):
    """Um pod que as outras políticas do chart aceitam."""
    container = {"name": "agentd", "image": image, "command": ["sleep", "100000"],
                 "securityContext": {"allowPrivilegeEscalation": False, "capabilities": {"drop": ["ALL"]}}}
    return {"apiVersion": "v1", "kind": "Pod", "metadata": {"name": name, "namespace": ns}, "spec": {
        "automountServiceAccountToken": False, "runtimeClassName": "kata", "containers": [container], "terminationGracePeriodSeconds": 0,
        "securityContext": {"runAsNonRoot": True, "runAsUser": 1000, "seccompProfile": {"type": "RuntimeDefault"}}, **extra}}


def sandbox(name, image, replicas=1):
    """O StatefulSet de uma sandbox."""
    labels = {"app": name}
    template = {"metadata": {"labels": labels}, "spec": pod(image)["spec"]}
    return {"apiVersion": "apps/v1", "kind": "StatefulSet", "metadata": {"name": name, "namespace": "ra-exec"},
            "spec": {"replicas": replicas, "selector": {"matchLabels": labels}, "template": template}}


def attempt(thing):
    """O que o cluster responderia, sem criar nada: a resposta que o guia manda conferir."""
    return kubectl("create", "--dry-run=server", "-f", "-", stdin=json.dumps(thing)).stderr


def answer(thing):
    """A resposta do Kyverno. Ficar sem ela, com ele no ar, é da máquina do teste, e não uma
    recusa: tenta de novo, e avisa."""
    for turn in range(1, 4):
        said = attempt(thing)
        if SILENT not in said:
            return said
        print(f"AVISO: o Kyverno não respondeu (tentativa {turn} de 3): {said.strip()}", flush=True)
    for line in kubectl(*KYVERNO, "logs", CONTROLLER, "--tail", "30").stdout.splitlines():
        print("FAIL kyverno:", line, flush=True)
    return said


def accepts(what, thing):
    if said := answer(thing):
        fail(f"deveria aceitar {what}: {said}")
    print("ok: aceita", what, flush=True)


def refuses(what, thing, why):
    said = attempt(thing) if why == SILENT else answer(thing)
    if why not in said:
        fail(f"deveria recusar {what} por '{why}', e disse: {said or 'aceito'}")
    print("ok: recusa", what, flush=True)


def uid(*args):
    return must(*args, "-o", "jsonpath={.metadata.uid}")


# --- registry

def send(method, path, data=None, kind="application/octet-stream"):
    url = path if path.startswith("http") else f"{PUSH}/v2/{path}"
    request = urllib.request.Request(url, data, {"Content-Type": kind}, method=method)
    with urllib.request.urlopen(request, timeout=30) as resp:
        return resp


def digest_of(data):
    return "sha256:" + hashlib.sha256(data).hexdigest()


def blob(repo, data):
    where = send("POST", f"{repo}/blobs/uploads/").headers["Location"]
    where = PUSH + where[where.index("/v2/"):]
    send("PUT", f"{where}{'&' if '?' in where else '?'}digest={digest_of(data)}", data)
    return {"digest": digest_of(data), "size": len(data)}


def manifest(repo, value, tag=None):
    data = json.dumps(value).encode()
    send("PUT", f"{repo}/manifests/{tag or digest_of(data)}", data, value["mediaType"])
    return {"mediaType": value["mediaType"], "digest": digest_of(data), "size": len(data)}


class Busybox:
    """O conteúdo das imagens de teste, do docker save."""

    def __init__(self, path):
        with tarfile.open(path) as tar:
            entry = json.load(tar.extractfile("manifest.json"))[0]
            self.config = json.load(tar.extractfile(entry["Config"]))
            self.layers = [tar.extractfile(name).read() for name in entry["Layers"]]

    def push(self, repo, label, tag=None):
        """Uma imagem própria para cada label: o conteúdo muda, e o digest também."""
        config = json.dumps({**self.config, "config": {**self.config["config"], "Labels": {"teste": label}}}).encode()
        layers = []
        for data in self.layers:
            kind = "application/vnd.oci.image.layer.v1.tar" + ("+gzip" if data[:2] == b"\x1f\x8b" else "")
            layers.append({"mediaType": kind, **blob(repo, data)})
        value = {"schemaVersion": 2, "mediaType": IMAGE_TYPE, "layers": layers,
                 "config": {"mediaType": "application/vnd.oci.image.config.v1+json", **blob(repo, config)}}
        if tag:
            manifest(repo, value, tag)
        return manifest(repo, value)


def attach(repo, subject, bundle):
    """Grava o bundle como o cosign: um referrer, achado pela etiqueta sha256-<digest>
    nos registries sem a API de referrers, como o ghcr.io e este."""
    data, notes = json.dumps(bundle).encode(), {"dev.sigstore.bundle.content": "dsse-envelope",
                                                "dev.sigstore.bundle.predicateType": SIGNED}
    empty = {"mediaType": "application/vnd.oci.empty.v1+json", **blob(repo, b"{}")}
    entry = manifest(repo, {"schemaVersion": 2, "mediaType": IMAGE_TYPE, "artifactType": BUNDLE, "config": empty,
                            "layers": [{"mediaType": BUNDLE, **blob(repo, data)}], "annotations": notes, "subject": subject})
    index = {"schemaVersion": 2, "mediaType": INDEX_TYPE, "manifests": [{**entry, "artifactType": BUNDLE, "annotations": notes}]}
    manifest(repo, index, subject["digest"].replace(":", "-"))


def ref(repo, image):
    return f"{REGISTRY}/{repo}@{image['digest']}"


# --- a instalação

def install(image, *args):
    """O chart, com todas as imagens da plataforma na mesma. Não espera os pods."""
    values = [f"--set=images.{name}={image}" for name in ("controlplane", "relay", "egress", "web", "sandbox", "dockerd", "web-editor")]
    return helm("upgrade", "--install", "remote-agents", "deploy/helm/remote-agents", "-n", "ra-control", "--create-namespace",
                "-f", "deploy/k8s/test-signatures-values.yaml", f"--set=registry.image={os.environ['RA_TEST_REGISTRY_IMAGE']}",
                *values, *args)


def installed(image, *args):
    out = install(image, *args)
    if out.returncode:
        fail(f"o helm não instalou: {out.stderr}")


# Tudo que não depende do Kyverno vai junto com a instalação dele, que demora.
kyverno = subprocess.Popen(["helm", "upgrade", "--install", "kyverno", "kyverno", "--repo", "https://kyverno.github.io/kyverno/",
                            "--version", os.environ["RA_TEST_KYVERNO"], "-n", "kyverno", "--create-namespace", "--wait",
                            "--timeout", "6m", *(f"--set={c}Controller.enabled=false" for c in ("background", "cleanup", "reports"))],
                           stdout=subprocess.DEVNULL)
START = f"{REGISTRY}/{PLATFORM}:inicio"
installed(START)
must("-n", "ra-control", "rollout", "status", "deploy/registry", "--timeout=180s")
forward = subprocess.Popen(["kubectl", "-n", "ra-control", "port-forward", "svc/registry", "15001:5000"], stdout=subprocess.DEVNULL)
try:
    def answers():
        try:
            return send("GET", "")
        except OSError:
            return None
    wait("registry no ar", answers, 60)

    busybox, sigstore, own = Busybox(DIR / "busybox.tar"), Sigstore(), Key()
    busybox.push(PLATFORM, "inicio", tag="inicio")
    signed, newer, late, unsigned, other, issuer, copied, keyed = (
        busybox.push(PLATFORM, label) for label in ("assinada", "nova", "tardia", "nua", "outra", "emissor", "copiada", "chave"))
    for image in (signed, newer, late):
        attach(PLATFORM, image, sigstore.sign(image["digest"], WORKFLOW))
    attach(PLATFORM, other, sigstore.sign(other["digest"], WORKFLOW.replace("acme", "evil")))
    attach(PLATFORM, issuer, sigstore.sign(issuer["digest"], WORKFLOW, "https://issuer.example.com"))
    attach(PLATFORM, copied, sigstore.sign(signed["digest"], WORKFLOW))
    attach(PLATFORM, keyed, sign_with_key(own, keyed["digest"]))
    impostor = busybox.push(PLATFORM, "impostora")
    attach(PLATFORM, impostor, Sigstore().sign(impostor["digest"], WORKFLOW))
    blueprint = busybox.push("remote-agents/blueprint-abc", "blueprint", tag="1")
    mirrored = busybox.push("remote-agents/mirror", "nova")
    attach("remote-agents/mirror", mirrored, sigstore.sign(mirrored["digest"], WORKFLOW))
    agent = busybox.push("remote-agents/agent-acme", "agente", tag="1")
    stranger = busybox.push("remote-agents/estranha", "estranha")

    # Uma sandbox de antes da política, com a imagem por etiqueta.
    apply(sandbox("antiga", START))
    wait("sandbox antiga no ar", lambda: kubectl("-n", "ra-exec", "wait", "--for=condition=Ready", "pod/antiga-0", "--timeout=1s").returncode == 0)

    if kyverno.wait():
        fail("o Kyverno não instalou")

    files, root = sigstore.tuf_repository()
    items = [{"key": path.replace("/", "_"), "path": path} for path in files]
    apply({"apiVersion": "v1", "kind": "Namespace", "metadata": {"name": "ra-test"}},
          {"apiVersion": "v1", "kind": "ConfigMap", "metadata": {"name": "tuf", "namespace": "ra-test"},
           "data": {path.replace("/", "_"): text for path, text in files.items()}},
          {"apiVersion": "v1", "kind": "Service", "metadata": {"name": "tuf", "namespace": "ra-test"},
           "spec": {"selector": {"app": "tuf"}, "ports": [{"port": 8080}]}},
          {"apiVersion": "apps/v1", "kind": "Deployment", "metadata": {"name": "tuf", "namespace": "ra-test"}, "spec": {
              "selector": {"matchLabels": {"app": "tuf"}}, "template": {"metadata": {"labels": {"app": "tuf"}}, "spec": {
                  # Com zero, o pod some da lista antes de o processo parar de responder.
                  "terminationGracePeriodSeconds": 1,
                  "containers": [{"name": "tuf", "image": BUSYBOX, "command": ["httpd", "-f", "-p", "8080", "-h", "/tuf"],
                                  "readinessProbe": {"httpGet": {"path": "/root.json", "port": 8080}, "periodSeconds": 1},
                                  "volumeMounts": [{"name": "tuf", "mountPath": "/tuf"}]}],
                  "volumes": [{"name": "tuf", "configMap": {"name": "tuf", "items": items}}]}}}})
    must("-n", "ra-test", "rollout", "status", "deploy/tuf", "--timeout=120s")

    (DIR / "signatures.json").write_text(json.dumps({"imageSignatures": {
        "enabled": True, "identity": r"https://github\.com/acme/remote-agents/\.github/workflows/release\.yml@refs/tags/v.*",
        "tuf": {"mirror": "http://tuf.ra-test.svc:8080", "root": base64.b64encode(root.encode()).decode()}}}))
    ON = ("-f", str(DIR / "signatures.json"))
    good = ref(PLATFORM, signed)
    installed(good, *ON)
    wait("política em vigor", lambda: UNPROVEN in attempt(pod(ref(PLATFORM, unsigned))))

    # --- o que entra e o que não entra
    for ns in ("ra-control", "ra-exec"):
        accepts(f"a imagem assinada em {ns}", pod(good, ns))
        refuses(f"a sem assinatura em {ns}", pod(ref(PLATFORM, unsigned), ns), UNPROVEN)
    refuses("a assinada por outro repositório", pod(ref(PLATFORM, other)), UNPROVEN)
    refuses("a assinada por outro emissor", pod(ref(PLATFORM, issuer)), UNPROVEN)
    refuses("a que leva a assinatura de outra imagem", pod(ref(PLATFORM, copied)), UNPROVEN)
    refuses("a de um Sigstore desconhecido", pod(ref(PLATFORM, impostor)), UNPROVEN)
    refuses("a etiqueta", pod(START), "imagens sem digest")
    refuses("a de um repositório desconhecido", pod(ref("remote-agents/estranha", stranger)), OUTSIDE)
    accepts("a de blueprint por digest", pod(ref("remote-agents/blueprint-abc", blueprint), "ra-exec"))
    refuses("a de blueprint por etiqueta", pod(f"{REGISTRY}/remote-agents/blueprint-abc:1"), "imagens sem digest")
    bad = {"name": "x", "image": ref("remote-agents/estranha", stranger)}
    refuses("a de um contêiner de inicialização", pod(good, initContainers=[bad]), OUTSIDE)

    def volume(image):
        return {"volumes": [{"name": "agente", "image": {"reference": image}}]}
    accepts("o agente montado por digest", pod(good, "ra-exec", **volume(ref("remote-agents/agent-acme", agent))))
    refuses("o volume de uma imagem desconhecida", pod(good, **volume(bad["image"])), OUTSIDE)
    accepts("qualquer imagem fora dos dois namespaces", pod(bad["image"], "default"))
    refuses("o StatefulSet com a sem assinatura", sandbox("x", ref(PLATFORM, unsigned)), UNPROVEN)

    apply(sandbox("nova", good), sandbox("parada", good, 0), pod(good, name="alvo"))
    wait("sandbox nova no ar", lambda: kubectl("-n", "ra-exec", "wait", "--for=condition=Ready", "pod/nova-0", "--timeout=1s").returncode == 0)
    debug = json.dumps({"spec": {"ephemeralContainers": [{**bad, "targetContainerName": "agentd"}]}})
    # Em ra-exec, a política de microVM já recusa qualquer um.
    said = kubectl("-n", "ra-control", "patch", "pod", "alvo", "--subresource=ephemeralcontainers", "-p", debug).stderr
    if OUTSIDE not in said:
        fail(f"deveria recusar o contêiner temporário: {said}")
    said = kubectl("-n", "ra-exec", "set", "image", "pod/nova-0", f"agentd={ref(PLATFORM, unsigned)}").stderr
    if UNPROVEN not in said:
        fail(f"deveria recusar a troca da imagem de um pod: {said}")
    print("ok: recusa trocar a imagem de um pod no ar e o contêiner temporário", flush=True)

    # --- a sandbox de antes: não cai, muda de rótulo, suspende, e só não volta
    def scale(name, replicas):
        return kubectl("-n", "ra-exec", "patch", "statefulset", name, "--type=merge", "-p", json.dumps({"spec": {"replicas": replicas}})).stderr

    def suspended(name):
        if said := scale(name, 0):
            fail(f"suspender {name} deveria funcionar: {said}")
        wait(f"{name} suspensa", lambda: kubectl("-n", "ra-exec", "get", "pod", f"{name}-0").returncode, 60)

    must("-n", "ra-exec", "label", "pod", "antiga-0", "teste=sim")
    suspended("antiga")
    if "imagens sem digest" not in scale("antiga", 1):
        fail("a retomada da sandbox antiga deveria ser recusada na hora")
    print("ok: a sandbox de antes suspende, e a retomada diz por que não", flush=True)

    # --- sem as chaves do Sigstore
    must("-n", "ra-test", "scale", "deploy/tuf", "--replicas=0")
    must("-n", "ra-test", "wait", "--for=delete", "pod", "-l", "app=tuf", "--timeout=60s")
    accepts("sem o TUF, a já conferida há pouco", pod(good))
    refuses("sem o TUF, a que ainda não foi conferida", pod(ref(PLATFORM, late)), UNPROVEN)
    must("-n", "ra-test", "scale", "deploy/tuf", "--replicas=1")
    must("-n", "ra-test", "rollout", "status", "deploy/tuf", "--timeout=120s")
    wait("de volta o TUF, aceita a que faltava", lambda: not attempt(pod(ref(PLATFORM, late))), 60)

    # --- sem o Kyverno. Um que caiu, e não um desinstalado: a imagem dele deixa de existir.
    platform_pod = must("-n", "ra-control", "get", "pod", "-l", "app=controlplane", "-o", "jsonpath={.items[0].metadata.uid}")
    running = uid("-n", "ra-exec", "get", "pod", "nova-0")
    must(*KYVERNO, "patch", CONTROLLER, "--type=json", "-p",
         json.dumps([{"op": "add", "path": "/spec/template/spec/nodeSelector", "value": {"teste": "nenhum"}},
                     {"op": "replace", "path": "/spec/strategy", "value": {"type": "Recreate"}}]))
    wait("Kyverno fora do ar", lambda: SILENT in attempt(pod(good)), 120)
    refuses("sem o Kyverno, até a assinada", pod(good), SILENT)
    accepts("sem o Kyverno, o que é de outro namespace", pod(bad["image"], "default"))
    if SILENT not in scale("parada", 1):
        fail("sem o Kyverno, a retomada deveria ser recusada na hora")
    if must("-n", "ra-exec", "get", "statefulset", "parada", "-o", "jsonpath={.spec.replicas}") != "0":
        fail("a sandbox recusada deveria continuar suspensa")
    out = install(ref(PLATFORM, newer), *ON)
    if not out.returncode or SILENT not in out.stderr:
        fail(f"sem o Kyverno, a atualização deveria ser recusada: {out.stderr}")
    if uid("-n", "ra-exec", "get", "pod", "nova-0") != running:
        fail("a sandbox ligada deveria continuar a mesma")
    if platform_pod != must("-n", "ra-control", "get", "pod", "-l", "app=controlplane", "-o", "jsonpath={.items[0].metadata.uid}"):
        fail("a atualização recusada derrubou o control plane")
    suspended("nova")
    must("-n", "ra-exec", "delete", "statefulset", "antiga", "--timeout=60s")
    print("ok: sem o Kyverno, o que está no ar continua, e suspender e apagar funcionam", flush=True)
    must(*KYVERNO, "patch", CONTROLLER, "--type=json", "-p", '[{"op":"remove","path":"/spec/template/spec/nodeSelector"}]')
    must(*KYVERNO, "rollout", "status", CONTROLLER, "--timeout=180s")
    wait("de volta o Kyverno, a sandbox retoma", lambda: not scale("nova", 1), 60)

    # --- atualizar, e trocar para a chave de quem assina de novo no próprio registry
    out = install(ref(PLATFORM, unsigned), *ON)
    if UNPROVEN not in out.stderr:
        fail(f"a atualização para imagens sem assinatura deveria ser recusada: {out.stderr}")
    installed(ref(PLATFORM, newer), *ON)
    print("ok: atualiza para a versão assinada, e não para a sem assinatura", flush=True)

    # Quem confere a atualização é a política de antes: um registry novo entra em dois passos.
    moved = ref("remote-agents/mirror", mirrored)
    if OUTSIDE not in (out := install(moved, *ON)).stderr:
        fail(f"o endereço novo deveria ser recusado antes de declarado: {out.stderr}")
    installed(ref(PLATFORM, newer), *ON, f"--set=imageSignatures.repositories={{{REGISTRY}/remote-agents/mirror}}")
    wait("endereço novo declarado", lambda: not attempt(pod(moved)), 60)
    installed(moved, *ON, f"--set=imageSignatures.repositories={{{REGISTRY}/{PLATFORM}}}")
    wait("o endereço antigo segue valendo", lambda: not attempt(pod(ref(PLATFORM, newer))), 60)
    print("ok: muda de registry em dois passos", flush=True)

    installed(ref(PLATFORM, newer), *ON, "--set=imageSignatures.auditOnly=true")
    wait("com auditOnly, aceita tudo", lambda: not attempt(pod(bad["image"])), 60)
    (DIR / "own.pub").write_text(own.public_pem)
    installed(ref(PLATFORM, newer), *ON, "--set-file", f"imageSignatures.publicKey={DIR / 'own.pub'}")
    wait("com chave própria, aceita a assinada por ela", lambda: not attempt(pod(ref(PLATFORM, keyed))), 60)
    refuses("com chave própria, a assinada só pelo workflow", pod(ref(PLATFORM, late)), UNPROVEN)
finally:
    forward.terminate()
print("ok: assinatura das imagens", flush=True)
