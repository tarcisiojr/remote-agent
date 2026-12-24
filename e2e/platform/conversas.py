"""Os serviços de chat simulados, em https://git.example.com/slack e /google-chat: a parte das
APIs que a plataforma usa para mandar mensagens. Quem escreve à plataforma, e assina, é o
cenário (support/conversa.ts).

O token do bot do Slack é "xoxb-<organização>". O que a plataforma mandou fica em /conversas,
e /conversas/chave cadastra a chave que assina os pedidos do Google.
"""
import itertools
import json
import re
import threading

lock = threading.Lock()
messages, keys = [], []
numbers = itertools.count(1)


def seen():
    with lock:
        return list(messages)


def add_key(key):
    with lock:
        keys.append(key)
    return {}


def keep(service, channel, thread, text):
    with lock:
        messages.append({"service": service, "channel": channel, "thread": thread, "text": text})


def slack(path, token, data):
    team = token.removeprefix("xoxb-")
    if team == token:
        return 200, {"ok": False, "error": "invalid_auth"}
    if path == "/auth.test":
        return 200, {"ok": True, "team": "Acme", "user": "agentes", "team_id": team, "user_id": "U0APP", "bot_id": "B0APP"}
    if path != "/chat.postMessage":
        return 200, {"ok": False, "error": "unknown_method"}
    stamp = f"1700000000.{next(numbers):06}"
    keep("slack", data["channel"], data.get("thread_ts", stamp), data["text"])
    return 200, {"ok": True, "ts": stamp}


def google(method, path, token, body):
    if path == "/oauth2/v3/certs":
        with lock:
            return 200, {"keys": list(keys)}
    if path == "/token":
        return 200, {"access_token": "acesso-do-app", "token_type": "Bearer", "expires_in": 3600}
    if token != "acesso-do-app":
        return 401, {"error": {"status": "UNAUTHENTICATED"}}
    if path == "/v1/spaces":
        return 200, {"spaces": []}
    found = re.fullmatch(r"/v1/(spaces/[\w-]+)/messages", path)
    if method != "POST" or not found:
        return 404, {"error": {"status": "NOT_FOUND"}}
    data = json.loads(body)
    thread = data.get("thread", {}).get("name") or f"{found[1]}/threads/{next(numbers)}"
    keep("google-chat", found[1], thread, data["text"])
    return 200, {"name": f"{found[1]}/messages/{next(numbers)}", "thread": {"name": thread}}


def server(method, path, headers, body):
    """Responde (código, corpo) ao que a plataforma pede, ou None se não é daqui."""
    token = headers.get("Authorization", "").removeprefix("Bearer ")
    if path.startswith("/slack/"):
        return slack(path.removeprefix("/slack"), token, json.loads(body or b"{}"))
    if path.startswith("/google-chat/"):
        return google(method, path.removeprefix("/google-chat"), token, body)
    return None
