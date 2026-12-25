#!/usr/bin/env python3
"""Regras de uma versão publicada: tag, changelog, imagens e chart.

Só a biblioteca padrão. Os scripts .sh ao lado cuidam do Docker e do registry.
"""
import argparse
import hashlib
import json
import os
import pathlib
import re
import shutil
import subprocess
import sys

ROOT = pathlib.Path(__file__).resolve().parents[2]
CHART = "deploy/helm/remote-agents"
# As imagens de agentes ficam de fora: veja docs/operations/versoes.md.
IMAGES = ["controlplane", "relay", "egress", "web", "sandbox", "dockerd", "web-editor"]
UNRELEASED = "Não lançado"
NUMBER = r"(?:0|[1-9]\d*)"
VERSION = re.compile(rf"({NUMBER}\.{NUMBER}\.{NUMBER})(-rc\.{NUMBER})?")
INDEX_TYPE = "application/vnd.oci.image.index.v1+json"


class ReleaseError(Exception):
    pass


def split_version(version):
    """Separa "1.2.3-rc.1" em ("1.2.3", True)."""
    m = VERSION.fullmatch(version)
    if not m:
        raise ReleaseError(f"versão inválida: {version!r} (use X.Y.Z ou X.Y.Z-rc.N)")
    return m[1], bool(m[2])


def chart_version(root):
    text = (root / CHART / "Chart.yaml").read_text()
    found = {k: re.findall(rf'^{k}: "?([^"\s]+)"?\s*$', text, re.M) for k in ("version", "appVersion")}
    if len(found["version"]) != 1 or found["version"] != found["appVersion"]:
        raise ReleaseError(f"version e appVersion precisam ser iguais no Chart.yaml: {found}")
    base, candidate = split_version(found["version"][0])
    if candidate:
        raise ReleaseError("o Chart.yaml leva a versão final; o -rc.N vem só da tag")
    return base


def changelog(root):
    """Devolve {título: (data, texto)} das seções do CHANGELOG.md."""
    text = (root / "CHANGELOG.md").read_text()
    text = re.sub(r"^\[[^\]]+\]: \S+$", "", text, flags=re.M)  # links do rodapé
    parts = re.split(r"^## \[([^\]]+)\](?: - (\S+))?[ \t]*$", text, flags=re.M)
    return {parts[i]: (parts[i + 1], parts[i + 2].strip()) for i in range(1, len(parts), 3)}


def notes(root, version):
    """O texto da versão. Uma candidata, ou um ensaio, aceita o que ainda não foi lançado."""
    base, candidate = split_version(version)
    sections = changelog(root)
    date, text = sections.get(base, (None, ""))
    if base in sections and not re.fullmatch(r"\d{4}-\d{2}-\d{2}", date or ""):
        raise ReleaseError(f"a seção [{base}] do CHANGELOG.md precisa da data: ## [{base}] - AAAA-MM-DD")
    if base not in sections and candidate:
        text = sections.get(UNRELEASED, (None, ""))[1]
    if not text:
        raise ReleaseError(f"o CHANGELOG.md não tem o texto da versão {base}")
    return text


def check(root, tag, branch):
    """Confere a versão antes de construir. Sem tag, é um ensaio, que não publica."""
    base = chart_version(root)
    values = (root / CHART / "values.yaml").read_text()
    for image in IMAGES:
        if not image_line(image).search(values) or not image_line(image).search(values)[2].endswith(f"/{image}:{base}"):
            raise ReleaseError(f"images.{image} do values.yaml precisa terminar em /{image}:{base}")
    if not tag:
        return f"{base}-rc.0", True
    if not tag.startswith("v"):
        raise ReleaseError(f"a tag precisa começar com v: {tag!r}")
    version = tag[1:]
    wanted, candidate = split_version(version)
    if wanted != base:
        raise ReleaseError(f"a tag é {tag}, mas o Chart.yaml está em {base}")
    notes(root, version)
    git = subprocess.run(["git", "merge-base", "--is-ancestor", "HEAD", f"origin/{branch}"], cwd=root)
    if git.returncode:
        raise ReleaseError(f"o commit da tag não está na {branch}")
    return version, candidate


# De quem é a assinatura que o cluster exige, até o caminho do workflow.
SIGNER = re.compile(r"^(  identity: )\S+?(/\\\.github/workflows/)", re.M)


def image_line(image):
    return re.compile(rf"^(  {image}: )(\S+)$", re.M)


def read_json(path):
    return json.loads(path.read_text())


def blob(layout, digest):
    algorithm, _, value = digest.partition(":")
    if algorithm != "sha256" or not re.fullmatch(r"[0-9a-f]{64}", value):
        raise ReleaseError(f"digest inválido: {digest!r}")
    return layout / "blobs" / algorithm / value


def layout_digest(layout):
    """O digest da única entrada de um layout OCI."""
    manifests = read_json(layout / "index.json")["manifests"]
    if len(manifests) != 1:
        raise ReleaseError(f"{layout} deveria ter uma entrada, e tem {len(manifests)}")
    return manifests[0]["digest"]


def merge(sources, target, platforms, annotations):
    """Junta os layouts de cada arquitetura num índice só e devolve o digest dele.

    Os atestados (SBOM e proveniência) vão junto: assinar o índice cobre tudo.
    """
    shutil.rmtree(target, ignore_errors=True)
    blobs = target / "blobs" / "sha256"
    blobs.mkdir(parents=True)
    manifests = []
    for source in sources:
        for file in (source / "blobs" / "sha256").iterdir():
            with file.open("rb") as f:
                if hashlib.file_digest(f, "sha256").hexdigest() != file.name:
                    raise ReleaseError(f"conteúdo não bate com o digest: {file}")
            if not (blobs / file.name).exists():
                try:
                    os.link(file, blobs / file.name)
                except OSError:  # outro disco
                    shutil.copyfile(file, blobs / file.name)
        manifests += read_json(blob(source, layout_digest(source)))["manifests"]
    images = [m for m in manifests if m["platform"]["os"] != "unknown"]
    found = sorted(f"{m['platform']['os']}/{m['platform']['architecture']}" for m in images)
    if found != sorted(platforms):
        raise ReleaseError(f"arquiteturas esperadas: {sorted(platforms)}; encontradas: {found}")
    attested = {m.get("annotations", {}).get("vnd.docker.reference.digest") for m in manifests if m not in images}
    if any(m["digest"] not in attested for m in images):
        raise ReleaseError(f"falta o SBOM ou a proveniência de uma arquitetura em {target.name}")
    index = {"schemaVersion": 2, "mediaType": INDEX_TYPE, "manifests": manifests, "annotations": annotations}
    data = json.dumps(index, indent=2, sort_keys=True).encode()
    digest = hashlib.sha256(data).hexdigest()
    (blobs / digest).write_bytes(data)
    (target / "oci-layout").write_text('{"imageLayoutVersion":"1.0.0"}')
    entry = {"mediaType": INDEX_TYPE, "digest": f"sha256:{digest}", "size": len(data)}
    (target / "index.json").write_text(json.dumps({"schemaVersion": 2, "manifests": [entry]}))
    return entry["digest"]


def pin_chart(root, target, refs, source):
    """Copia o chart para target com cada imagem apontada por digest, e a identidade de
    quem as assina: o workflow de source, que num fork é outro."""
    shutil.rmtree(target, ignore_errors=True)
    shutil.copytree(root / CHART, target)
    values = target / "values.yaml"
    text = values.read_text()
    for image in IMAGES:
        if "@sha256:" not in refs[image]:
            raise ReleaseError(f"{image} sem digest: {refs[image]}")
        text, count = image_line(image).subn(lambda m: m[1] + refs[image], text)
        if count != 1:
            raise ReleaseError(f"images.{image} aparece {count} vezes no values.yaml")
    signer = source.replace(".", r"\.")
    text, count = SIGNER.subn(lambda m: m[1] + signer + m[2], text)
    if count != 1:
        raise ReleaseError(f"imageSignatures.identity aparece {count} vezes no values.yaml")
    values.write_text(text)


def release_notes(root, version, chart, refs, source):
    images = "\n".join(refs[i] for i in IMAGES)
    return f"""{notes(root, version)}

## Instalar

```bash
helm upgrade --install remote-agents oci://{chart} --version {version} -n ra-control -f values.yaml
```

Antes, confira a assinatura; e, se já usa a plataforma, copie o banco: [como fazer]({source}/blob/v{version}/docs/operations/versoes.md).

```
{images}
```
"""


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="command", required=True)
    sub.add_parser("images", help="lista as imagens publicáveis")
    p = sub.add_parser("check", help="confere tag, chart e changelog")
    p.add_argument("--tag", default="")
    p.add_argument("--branch", default="main")
    p = sub.add_parser("digest", help="mostra o digest de um layout OCI")
    p.add_argument("layout", type=pathlib.Path)
    p = sub.add_parser("assemble", help="junta as arquiteturas e prepara o chart e as notas")
    p.add_argument("version")
    p.add_argument("repository", help="ex.: ghcr.io/acme")
    p.add_argument("built", type=pathlib.Path)
    p.add_argument("target", type=pathlib.Path)
    p.add_argument("--arch", action="append", required=True)
    p.add_argument("--source", required=True, help="endereço do repositório de código")
    a = parser.parse_args(argv)
    try:
        if a.command == "images":
            print(*IMAGES)
        elif a.command == "check":
            version, candidate = check(ROOT, a.tag, a.branch)
            print(f"version={version}\nprerelease={str(candidate).lower()}")
        elif a.command == "digest":
            print(layout_digest(a.layout))
        elif a.command == "assemble":
            split_version(a.version)
            annotations = {f"org.opencontainers.image.{k}": v
                           for k, v in {"version": a.version, "source": a.source}.items()}
            refs = {}
            for image in IMAGES:
                digest = merge([a.built / f"{image}-{arch}" for arch in a.arch], a.target / image,
                               [f"linux/{arch}" for arch in a.arch], annotations)
                refs[image] = f"{a.repository}/remote-agents/{image}:{a.version}@{digest}"
                print(refs[image])
            pin_chart(ROOT, a.target / "chart-source", refs, a.source)
            text = release_notes(ROOT, a.version, f"{a.repository}/charts/remote-agents", refs, a.source)
            (a.target / "notes.md").write_text(text)
    except (ReleaseError, OSError, KeyError) as e:
        sys.exit(f"release: {e}")


if __name__ == "__main__":
    main()
