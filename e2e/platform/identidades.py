"""O provedor de login simulado, em OpenID Connect: publica o endereço e a chave de
cada emissor e troca cada código uma vez.

Quem assina o ID token é o cenário (support/identidade.ts), com a chave que ele criou:
a plataforma confere a assinatura de verdade. O que a pessoa faria na página do
provedor chega por /identidades/<ação>.
"""
import base64
import re
import secrets
import threading
from urllib.parse import parse_qs, unquote, urlencode, urlsplit

lock = threading.RLock()
issuers, codes = {}, {}


def credentials(headers, data):
    """O client e o segredo, no cabeçalho ou no corpo: o padrão aceita os dois."""
    basic = headers.get("Authorization", "")
    if basic.startswith("Basic "):
        return tuple(unquote(part) for part in base64.b64decode(basic[6:]).decode().split(":", 1))
    return data.get("client_id"), data.get("client_secret")


def server(method, path, headers, body):
    """Responde (código, corpo) ao que a plataforma pede, ou None se não é daqui."""
    found = re.fullmatch(r"/idp/([\w-]+)/(\.well-known/openid-configuration|chaves|token)", path)
    with lock:
        if not found or found[1] not in issuers:
            return None
        issuer, what = issuers[found[1]], found[2]
        if what == "chaves":
            return 200, {"keys": [issuer["key"]]}
        if what != "token":
            url = issuer["url"]
            return 200, {
                "issuer": url, "authorization_endpoint": f"{url}/entrar", "token_endpoint": f"{url}/token", "jwks_uri": f"{url}/chaves",
                "response_types_supported": ["code"], "subject_types_supported": ["public"], "id_token_signing_alg_values_supported": ["RS256"],
                "scopes_supported": ["openid", "profile", "email", "groups"],
            }
        data = {name: values[0] for name, values in parse_qs(body.decode()).items()}
        code = codes.pop(data.get("code"), None)
        if method != "POST" or credentials(headers, data) != (issuer["client"], issuer["secret"]):
            return 401, {"error": "invalid_client"}
        if not code or code["issuer"] != found[1] or data.get("redirect_uri") != issuer["callback"]:
            return 400, {"error": "invalid_grant"}
        return 200, {"access_token": secrets.token_hex(20), "token_type": "Bearer", "expires_in": 60, "id_token": code["idToken"]}


def act(action, data):
    with lock:
        if action == "cadastrar":
            issuers[data["name"]] = data
        elif action == "apagar":
            issuers.pop(data["name"], None)
        elif action == "entrar":
            page, issuer = urlsplit(data["page"]), issuers[data["name"]]
            asked = {name: values[0] for name, values in parse_qs(page.query).items()}
            sent = (f"{page.scheme}://{page.netloc}{page.path}", asked["client_id"], asked["redirect_uri"], asked["response_type"])
            if sent != (f"{issuer['url']}/entrar", issuer["client"], issuer["callback"], "code"):
                raise ValueError("a plataforma pediu o login de outro jeito")
            code = secrets.token_hex(20)
            codes[code] = {"issuer": data["name"], "idToken": data["idToken"]}
            return {"url": f"{issuer['callback']}?{urlencode({'code': code, 'state': asked['state']})}"}
    return {}
