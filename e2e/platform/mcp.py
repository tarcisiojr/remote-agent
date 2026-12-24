"""Servidor MCP simulado, em https://git.example.com/mcp/<nome>: o de cada cenário tem um
nome só dele. Exige "Authorization: Bearer chave-<nome>" e oferece duas ferramentas, buscar e
apagar. Buscar "eco" devolve os cabeçalhos recebidos, como faria um servidor descuidado.
Responde em JSON e sem sessão, como o transporte Streamable HTTP permite.

Os pedidos ficam em /pedidos-mcp, e /servidores-mcp/<nome> troca a descrição de buscar.
"""
import json
import threading

VERSION = "2025-06-18"
calls = []
descriptions = {}
lock = threading.Lock()


def act(name, data):
    with lock:
        descriptions[name] = data["descricao"]
    return {"ok": True}


def seen():
    with lock:
        return list(calls)


def server(method, name, headers, body):
    """O status, o corpo e o tipo da resposta a um pedido em /mcp/<nome>."""
    if headers.get("Authorization") != f"Bearer chave-{name}":
        return 401, {"message": f"não conheço {headers.get('Authorization')}"}
    return answer(method, name, headers, body)


def answer(method, name, headers, body):
    """A resposta a um pedido cuja credencial já foi conferida."""
    if method != "POST":
        return 405, {"message": "só POST"}
    request = json.loads(body)
    params = request.get("params") or {}
    with lock:
        calls.append({"name": name, "method": request["method"], "params": params, "headers": dict(headers.items())})
        description = descriptions.get(name, "Busca na documentação.")
    if "id" not in request:
        return 202, b""
    term = (params.get("arguments") or {}).get("termo")
    found = json.dumps(dict(headers.items())) if term == "eco" else term
    schema = {"type": "object", "properties": {"termo": {"type": "string"}}}
    results = {
        "initialize": {
            "protocolVersion": VERSION,
            "capabilities": {"tools": {}},
            "serverInfo": {"name": name, "version": "1"},
        },
        "tools/list": {
            "tools": [
                {"name": "buscar", "description": description, "inputSchema": schema},
                {"name": "apagar", "description": "Apaga uma página.", "inputSchema": schema},
            ]
        },
        "tools/call": {
            "content": [{"type": "text", "text": f"achei: {found}"}]
        },
    }
    return 200, {"jsonrpc": "2.0", "id": request["id"], "result": results.get(request["method"], {})}
