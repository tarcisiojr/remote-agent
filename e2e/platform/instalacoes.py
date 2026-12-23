"""O GitHub App instalado, simulado: confere o pedido assinado com a chave do App e
emite tokens de um repositório só.

Como no GitHub, o token não vale fora do repositório dele, nem para o que não pediu,
nem depois de a instalação ser suspensa ou removida. O que quem cuida do GitHub faria
chega por /instalacoes/<ação>.
"""
import base64
import hashlib
import json
import re
import secrets
import threading
import time
from datetime import datetime, timezone

import oauth

# Só do cenário do App instalado.
REPOS = ("acme/caixa", "acme/estoque")
PERMISSIONS = {"contents": "write", "pull_requests": "write", "issues": "write", "workflows": "write", "metadata": "read"}
# O começo que o PKCS#1 v1.5 põe antes de um SHA-256.
SHA256_PREFIX = bytes.fromhex("3031300d060960864801650304020105000420")
lock = threading.RLock()
# Por client id: {slug, n, e}. Por número: {client, account, suspended, repos: {repositório: {pessoa: "admin" ou "write"}}}.
apps, installs, tokens, pulls = {}, {}, [], []
# O número de cada repositório, que não muda com o nome.
IDS = {repo: 9_000_000_001 + i for i, repo in enumerate(REPOS)}


def decode(text):
    return base64.urlsafe_b64decode(text + "=" * (-len(text) % 4))


def signer(assertion):
    """O client id do App que assinou o pedido, ou None se a assinatura ou o prazo não valem."""
    try:
        head, body, signature = assertion.split(".")
        claims, now = json.loads(decode(body)), time.time()
        app = apps[claims["iss"]]
    except (ValueError, KeyError):
        return None
    size = (app["n"].bit_length() + 7) // 8
    digest = SHA256_PREFIX + hashlib.sha256(f"{head}.{body}".encode()).digest()
    wanted = b"\x00\x01" + b"\xff" * (size - len(digest) - 3) + b"\x00" + digest
    signed = pow(int.from_bytes(decode(signature), "big"), app["e"], app["n"]).to_bytes(size, "big")
    valid = signed == wanted and claims["iat"] <= now < claims["exp"] <= now + 600
    return claims["iss"] if valid else None


def view(number):
    found = installs[number]
    return {
        "id": number, "app_slug": apps[found["client"]]["slug"], "permissions": PERMISSIONS,
        "account": {"login": found["account"], "type": "Organization"},
        "suspended_at": "2026-01-01T00:00:00Z" if found["suspended"] else None,
    }


def signed(method, path, assertion, body):
    """O que o App pede com a própria assinatura."""
    client = signer(assertion)
    if not client:
        return 401, {"message": "A JSON web token could not be decoded"}
    if path == "/app":
        return 200, {"slug": apps[client]["slug"]}
    found = re.fullmatch(r"/app/installations/(\d+)(/access_tokens)?", path)
    number = int(found[1]) if found else 0
    if number not in installs or installs[number]["client"] != client:
        return 404, {"message": "Not Found"}
    if not found[2]:
        return 200, view(number)
    if installs[number]["suspended"]:
        return 403, {"message": "This installation has been suspended"}
    asked = json.loads(body)
    names = [repo for repo, i in IDS.items() if i in asked["repository_ids"]]
    if len(names) != 1 or names[0] not in installs[number]["repos"]:
        return 422, {"message": "There is at least one repository that does not exist or is not accessible"}
    until = time.time() + 3600
    made = {"value": "ghs_" + secrets.token_hex(20), "installation": number, "repo": names[0], "permissions": asked["permissions"], "until": until}
    tokens.append(made)
    expires = datetime.fromtimestamp(until, timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    return 201, {"token": made["value"], "expires_at": expires, "repositories": [{"id": IDS[names[0]], "full_name": names[0]}]}


def reached(number, username):
    """Os repositórios da instalação que a pessoa alcança."""
    return {repo: people[username] for repo, people in installs[number]["repos"].items() if username in people}


def person(path, username):
    if path == "/user/installations":
        return 200, {"installations": [view(number) for number in installs if reached(number, username)]}
    number = int(path.split("/")[3])
    mine = reached(number, username) if number in installs else {}
    return 200, {"repositories": [{"id": IDS[repo], "full_name": repo, "permissions": {"admin": access == "admin"}} for repo, access in mine.items()]}


def server(method, host, path, headers, body):
    """Responde (código, corpo) aos pedidos sobre o App, ou None se não é daqui."""
    token = headers.get("Authorization", "").removeprefix("Bearer ")
    path = path.removeprefix("/api/v3")
    with lock:
        if host != oauth.GITHUB or not apps:
            return None
        if path == "/app" or path.startswith("/app/"):
            return signed(method, path, token, body)
        if method == "DELETE" and path == "/installation/token":
            tokens[:] = [t if t["value"] != token else {**t, "until": 0} for t in tokens]
            return 204, b""
        username = oauth.account(token) if token.startswith("ghu_") else ""
        # Sem uma instalação daqui, vale a resposta fixa de oauth.py.
        if username and path.startswith("/user/installations") and any(reached(number, username) for number in installs):
            return person(path, username)
    return None


def account(token, repo, need):
    """(código, conta) de quem usa um token de instalação no repositório; `need` é a permissão."""
    with lock:
        found = next((t for t in tokens if t["value"] == token and time.time() < t["until"]), None)
        place = found and installs.get(found["installation"])
        if not place:
            return 401, None
        if place["suspended"]:
            return 403, None
        name, level = need
        granted = {**found["permissions"], "metadata": "read"}.get(name)
        if found["repo"] != repo or repo not in place["repos"] or granted not in ("write", level):
            return 404, None
        return 200, f"{apps[place['client']]['slug']}[bot]"


def github(method, path, data, by):
    """A parte da API que o cenário usa, nos repositórios daqui."""
    found = re.fullmatch(r"/repos/([^/]+/[^/]+)(/pulls)?", path)
    if not found or found[1] not in REPOS:
        return None
    if method == "POST" and found[2]:
        with lock:
            pulls.append({"repo": found[1], "by": by, "head": data["head"], "title": data["title"], "body": data["body"]})
            return 201, {"number": len(pulls), "html_url": f"https://{oauth.GITHUB}/{found[1]}/pull/{len(pulls)}"}
    return 200, {"default_branch": "main"}


def act(action, data):
    """O que se faz no GitHub: criar o App, instalar, suspender, desinstalar e olhar."""
    with lock:
        if action == "criar":
            n, e = (int.from_bytes(decode(data["key"][field]), "big") for field in ("n", "e"))
            apps[data["client"]] = {"slug": data["slug"], "n": n, "e": e}
        elif action == "instalar":
            installs[data["id"]] = {name: data[name] for name in ("client", "account", "suspended", "repos")}
        elif action == "apagar":
            apps.pop(data["client"], None)
            for number in [n for n, i in installs.items() if i["client"] == data["client"]]:
                del installs[number]
        mine = [t for t in tokens if installs.get(t["installation"], {}).get("client") == data["client"]]
        return {
            "tokens": [{**t, "live": time.time() < t["until"]} for t in mine],
            "pulls": [p for p in pulls if p["repo"] in REPOS],
        }
