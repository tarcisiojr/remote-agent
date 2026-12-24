"""Servidor MCP simulado que pede o login de cada pessoa, em
https://git.example.com/mcp-login/<nome>, e o servidor de login dele, em
https://git.example.com/entrar/<nome>. As ferramentas são as de mcp.py.

Segue a parte da especificação MCP de 2026-07-28 que a plataforma usa: os dados do login
(RFC 9728 e RFC 8414), o cadastro automático (RFC 7591), PKCE com S256, `resource`
(RFC 8707), `iss` na volta (RFC 9207) e a revogação (RFC 7009). Cada código e cada token de
renovação valem uma vez.

A página em que a pessoa autoriza é o navegador do cenário que serve: ele pergunta a
/logins-mcp/autorizar para onde a volta vai. /logins-mcp/situacao diz o que houve.
"""
import base64
import hashlib
import json
import secrets
import threading
import time
from urllib.parse import parse_qs, urlencode, urlsplit

import mcp

HOST = "https://git.example.com"
SCOPES = ["docs:ler"]
# Quanto vale cada acesso, em segundos: o cenário passa por mais de um.
LIFE = 12
lock = threading.RLock()
clients, codes, grants, issued, renewals = {}, {}, [], {}, {}


def issue(grant):
    grant["access"], grant["refresh"], grant["until"] = secrets.token_hex(20), secrets.token_hex(20), time.time() + LIFE
    issued.setdefault(grant["name"], []).extend([grant["access"], grant["refresh"]])
    return 200, {"access_token": grant["access"], "token_type": "Bearer", "expires_in": LIFE,
                 "refresh_token": grant["refresh"], "scope": grant["scope"]}


def token(name, data):
    client = clients.get(data.get("client_id"))
    if not client or client["name"] != name:
        return 401, {"error": "invalid_client"}
    if data.get("resource") != f"{HOST}/mcp-login/{name}":
        return 400, {"error": "invalid_target"}
    if data["grant_type"] == "refresh_token":
        found = next((g for g in grants if g["client"] == data["client_id"] and g["refresh"] == data["refresh_token"]), None)
        if not found:
            return 400, {"error": "invalid_grant"}
        renewals[name] = renewals.get(name, 0) + 1
        return issue(found)
    code = codes.pop(data.get("code"), None)
    proof = base64.urlsafe_b64encode(hashlib.sha256(data.get("code_verifier", "").encode()).digest()).decode().rstrip("=")
    if not code or (code["client"], code["challenge"], code["callback"]) != (data["client_id"], proof, data.get("redirect_uri")):
        return 400, {"error": "invalid_grant"}
    grants.append({"name": name, "client": data["client_id"], "scope": code["scope"]})
    return issue(grants[-1])


def protected(method, name, headers, body):
    """O servidor MCP: sem um token dele, diz onde se faz o login."""
    given = headers.get("Authorization", "").removeprefix("Bearer ")
    with lock:
        known = any(g["name"] == name and g["access"] == given and time.time() < g["until"] for g in grants)
    if known:
        return mcp.answer(method, name, headers, body)
    where = f"{HOST}/.well-known/oauth-protected-resource/mcp-login/{name}"
    return 401, {"message": "entre com a sua conta"}, "application/json", [("WWW-Authenticate", f'Bearer resource_metadata="{where}"')]


def server(method, path, headers, body):
    """Responde ao que a plataforma pede, ou None se não é daqui."""
    parts = path.strip("/").split("/")
    if parts[0] == "mcp-login" and len(parts) == 2:
        return protected(method, parts[1], headers, body)
    if parts[:3] == [".well-known", "oauth-protected-resource", "mcp-login"]:
        name = parts[3]
        return 200, {"resource": f"{HOST}/mcp-login/{name}", "authorization_servers": [f"{HOST}/entrar/{name}"], "scopes_supported": SCOPES}
    if parts[:3] == [".well-known", "oauth-authorization-server", "entrar"]:
        at = f"{HOST}/entrar/{parts[3]}"
        return 200, {
            "issuer": at, "authorization_endpoint": f"{at}/autorizar", "token_endpoint": f"{at}/token",
            "registration_endpoint": f"{at}/cadastro", "revocation_endpoint": f"{at}/revogar",
            "response_types_supported": ["code"], "code_challenge_methods_supported": ["S256"],
            "token_endpoint_auth_methods_supported": ["none"], "authorization_response_iss_parameter_supported": True,
        }
    if parts[0] != "entrar" or len(parts) != 3 or method != "POST":
        return None
    name, what = parts[1:]
    with lock:
        if what == "cadastro":
            client = secrets.token_hex(8)
            clients[client] = {"name": name, "callbacks": json.loads(body)["redirect_uris"]}
            return 201, {"client_id": client, "token_endpoint_auth_method": "none"}
        data = {key: values[0] for key, values in parse_qs(body.decode()).items()}
        if what == "token":
            return token(name, data)
        if what == "revogar":
            grants[:] = [g for g in grants if data["token"] not in (g["access"], g["refresh"])]
            return 200, b""
    return None


def act(action, data):
    """O que se faz fora da plataforma: autorizar e olhar."""
    with lock:
        if action == "autorizar":
            page = urlsplit(data["page"])
            asked = {key: values[0] for key, values in parse_qs(page.query).items()}
            name = page.path.split("/")[2]
            client = clients[asked["client_id"]]
            if client["name"] != name or asked["redirect_uri"] not in client["callbacks"]:
                raise ValueError("a plataforma não se cadastrou aqui")
            if (asked["response_type"], asked["code_challenge_method"]) != ("code", "S256"):
                raise ValueError("autorização sem PKCE")
            if asked["resource"] != f"{HOST}/mcp-login/{name}":
                raise ValueError("autorização para outro servidor")
            code = secrets.token_hex(20)
            codes[code] = {"client": asked["client_id"], "challenge": asked["code_challenge"], "callback": asked["redirect_uri"], "scope": asked["scope"]}
            issued.setdefault(name, []).extend([code, asked["state"]])
            back = {"code": code, "state": asked["state"], "iss": f"{HOST}/entrar/{name}"}
            return {"url": f"{asked['redirect_uri']}?{urlencode(back)}"}
        name = data["name"]
        return {"live": sum(g["name"] == name for g in grants), "issued": issued.get(name, []), "renewals": renewals.get(name, 0),
                "clients": sum(c["name"] == name for c in clients.values())}
