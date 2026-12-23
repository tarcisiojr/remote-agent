"""A aplicação que o agente teria feito, em localhost:3000 dentro da sandbox: uma página com
WebSocket, um cookie para o domínio pai, um formulário com no-referrer e /visto, que diz os
cabeçalhos que recebeu."""

import base64
import hashlib
import json
import os
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PAGE = """<!doctype html><title>Loja</title><h1>Carrinho</h1><p id="canal">canal fechado</p>
<form method="post"><button>Comprar</button></form><script>
const canal = new WebSocket(`ws://${location.host}/canal`), texto = document.getElementById("canal")
canal.onmessage = () => (texto.textContent = "canal aberto")
canal.onclose = () => (texto.textContent = "canal cortado")
</script>"""


class App(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def do_POST(self):
        self.reply("<h1>Compra feita</h1>", "text/html")

    def do_GET(self):
        if self.path == "/canal":
            return self.channel()
        if self.path == "/visto":
            return self.reply(json.dumps(dict(self.headers)), "application/json")
        self.reply(PAGE, "text/html")

    def reply(self, body, media):
        self.send_response(200)
        self.send_header("Content-Type", media)
        self.send_header("Referrer-Policy", "no-referrer")
        self.send_header("Content-Length", str(len(body.encode())))
        self.send_header("Set-Cookie", "carrinho=1; Domain=preview.localhost; Path=/")
        self.end_headers()
        self.wfile.write(body.encode())

    def channel(self):
        """Manda "oi" a cada décimo de segundo, até a conexão cair."""
        key = self.headers["Sec-WebSocket-Key"] + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
        self.send_response(101)
        self.send_header("Upgrade", "websocket")
        self.send_header("Connection", "Upgrade")
        self.send_header("Sec-WebSocket-Accept", base64.b64encode(hashlib.sha1(key.encode()).digest()).decode())
        self.end_headers()
        self.close_connection = True
        try:
            while True:
                self.wfile.write(b"\x81\x02oi")
                time.sleep(0.1)
        except OSError:
            pass


with open("/tmp/aplicacao.pid", "w") as pid:
    pid.write(str(os.getpid()))
ThreadingHTTPServer(("127.0.0.1", 3000), App).serve_forever()
