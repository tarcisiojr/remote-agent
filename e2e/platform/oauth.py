"""O OAuth simulado do GitLab e do GitHub App: a página em que a pessoa autoriza,
a troca de tokens e a revogação.

Como nos servidores de verdade, cada código e cada token de renovação valem uma
vez, e renovar derruba na hora o acesso anterior. O que a pessoa e quem cuida do
servidor fariam chega por /autorizacoes/<ação>.
"""
import base64
import hashlib
import json
import re
import secrets
import threading
import time
from urllib.parse import parse_qs, urlencode, urlsplit

GITHUB = "github.example.com"
lock = threading.RLock()
apps, codes, grants = {}, {}, []


def account(token):
    """De quem é o token; vazio se ele não vale. "token-ana" é o token pessoal de ana."""
    if token.startswith("token-"):
        return token.removeprefix("token-")
    with lock:
        return next((g["username"] for g in grants if token and g["access"] == token and time.time() < g["until"]), "")


def issue(grant):
    app = apps[grant["client"]]
    prefixes = ("ghu_", "ghr_") if app["host"] == GITHUB else ("", "")
    grant["access"], grant["refresh"] = (p + secrets.token_hex(20) for p in prefixes)
    grant["until"] = time.time() + grant["life"]
    app["issued"] += [grant["access"], grant["refresh"]]
    return 200, {"access_token": grant["access"], "token_type": "bearer", "expires_in": grant["life"], "refresh_token": grant["refresh"]}


def exchange(host, data):
    app = apps.get(data.get("client_id"))
    # O GitHub recusa com 200 e o motivo no corpo.
    refused = 200 if host == GITHUB else 400
    if not app or app["host"] != host or (app["secret"], app["callback"]) != (data.get("client_secret"), data.get("redirect_uri")):
        return refused, {"error": "incorrect_client_credentials" if host == GITHUB else "invalid_client"}
    if data.get("grant_type") == "refresh_token":
        found = next((g for g in grants if g["refresh"] == data["refresh_token"]), None)
        if not found:
            return refused, {"error": "bad_refresh_token" if host == GITHUB else "invalid_grant"}
        app["renewals"] += 1
        return issue(found)
    code = codes.pop(data.get("code"), None)
    proof = base64.urlsafe_b64encode(hashlib.sha256(data.get("code_verifier", "").encode()).digest()).decode().rstrip("=")
    if not code or code["client"] != data["client_id"] or code["challenge"] != proof:
        return refused, {"error": "bad_verification_code" if host == GITHUB else "invalid_grant"}
    grants.append({"client": code["client"], "username": code["username"], "life": code["life"]})
    return issue(grants[-1])


def drop(match):
    grants[:] = [g for g in grants if not match(g)]


def revoke_github(client, what, authorization, token):
    basic = base64.b64decode(authorization.removeprefix("Basic ")).decode()
    if client not in apps or basic != f"{client}:{apps[client]['secret']}":
        return 401, {"message": "Bad credentials"}
    found = next((g for g in grants if g["access"] == token and time.time() < g["until"]), None)
    if not found:
        return 404, {"message": "Not Found"}
    drop(lambda g: g is found or what == "grant" and (g["client"], g["username"]) == (client, found["username"]))
    return 204, b""


def server(method, host, path, headers, body):
    """Responde (código, corpo) ao que a plataforma pede, ou None se não é daqui."""
    token = headers.get("Authorization", "").removeprefix("Bearer ")
    with lock:
        if method == "POST" and path == ("/login/oauth/access_token" if host == GITHUB else "/oauth/token"):
            return exchange(host, json.loads(body))
        if host != GITHUB and method == "POST" and path == "/oauth/revoke":
            data = json.loads(body)
            if apps.get(data["client_id"], {}).get("secret") != data["client_secret"]:
                return 403, {"error": "unauthorized_client"}
            drop(lambda g: data["token"] in (g["access"], g["refresh"]))
            return 200, {}
        if host != GITHUB and path == "/oauth/token/info":
            return (200, {"scope": ["api", "write_repository"]}) if account(token) else (401, {"error": "invalid_token"})
        found = re.fullmatch(r"/api/v3/applications/([^/]+)/(token|grant)", path)
        if method == "DELETE" and host == GITHUB and found:
            return revoke_github(found[1], found[2], headers.get("Authorization", ""), json.loads(body)["access_token"])
        if host == GITHUB and path == "/api/v3/user/installations" and token.startswith("ghu_") and account(token):
            access = {name: "write" for name in ("contents", "pull_requests", "issues", "workflows", "organization_projects")}
            return 200, {"installations": [{"account": {"login": "acme"}, "permissions": access}]}
    return None


def act(action, data):
    """O que se faz fora da plataforma: cadastrar a aplicação, autorizar, revogar e olhar."""
    with lock:
        if action == "cadastrar":
            apps[data["client"]] = {**data, "issued": [], "renewals": 0}
        elif action == "autorizar":
            page = urlsplit(data["page"])
            asked = {name: values[0] for name, values in parse_qs(page.query).items()}
            app = apps[asked["client_id"]]
            path = "/login/oauth/authorize" if app["host"] == GITHUB else "/oauth/authorize"
            if (page.scheme, page.netloc, page.path) != ("https", app["host"], path) or asked["redirect_uri"] != app["callback"]:
                raise ValueError("a página de autorização não é a do servidor")
            if asked["response_type"] != "code" or asked["code_challenge_method"] != "S256":
                raise ValueError("autorização sem PKCE")
            code = secrets.token_hex(20)
            codes[code] = {"client": asked["client_id"], "username": data["username"], "life": data["life"], "challenge": asked["code_challenge"]}
            app["issued"] += [code, asked["state"]]
            return {"url": f"{app['callback']}?{urlencode({'code': code, 'state': asked['state']})}", "scope": asked.get("scope", "")}
        elif action == "revogar":
            drop(lambda g: g["username"] == data["username"])
        app = apps.get(data.get("client"), {"issued": [], "renewals": 0})
        live = [g["username"] for g in grants if g["client"] == data.get("client")]
        return {"live": live, "issued": app["issued"], "renewals": app["renewals"]}
