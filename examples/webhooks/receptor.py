"""Receptor de webhooks da plataforma, só com o Python (3.9 ou mais novo).

    WEBHOOK_SECRET=whsec_... python3 receptor.py
"""

import base64
import hashlib
import hmac
import json
import os
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer


def verify(secret, headers, body):
    """Confere o horário e a assinatura. body são os bytes exatos que chegaram:
    ler o JSON e escrevê-lo de novo os muda, e a assinatura não bate mais."""
    event_id, timestamp = headers.get("webhook-id", ""), headers.get("webhook-timestamp", "")
    if not timestamp.isdecimal() or abs(time.time() - int(timestamp)) > 300:
        raise ValueError("horário fora da janela de 5 minutos")
    key = base64.b64decode(secret.removeprefix("whsec_"))
    if not key:
        raise ValueError("WEBHOOK_SECRET inválido")
    digest = hmac.new(key, f"{event_id}.{timestamp}.".encode() + body, hashlib.sha256).digest()
    want = b"v1," + base64.b64encode(digest)
    # Durante a troca do segredo vêm duas assinaturas: basta uma bater.
    signatures = headers.get("webhook-signature", "").encode().split()
    if not any(hmac.compare_digest(got, want) for got in signatures):
        raise ValueError("assinatura inválida")


def listen(handle):
    """Sobe o receptor. handle recebe cada evento uma vez; se ele falhar, a
    plataforma envia de novo mais tarde."""
    secret = os.environ["WEBHOOK_SECRET"]
    # Os eventos já tratados: a mesma entrega pode chegar mais de uma vez. Com
    # mais de uma cópia deste programa, guarde-os num banco.
    seen = set()

    class Receiver(BaseHTTPRequestHandler):
        timeout = 10

        def do_POST(self):
            size = int(self.headers.get("content-length") or 0)
            if size > 1 << 20:
                return self.answer(413)
            body = self.rfile.read(size)
            try:
                verify(secret, self.headers, body)
                event = json.loads(body)
            except ValueError as err:
                return self.answer(401, str(err))
            if event["id"] not in seen:
                seen.add(event["id"])
                try:
                    handle(event)
                except Exception as err:
                    print("falhou", event["id"], err, flush=True)
                    seen.discard(event["id"])
                    return self.answer(500, "tente de novo")
            self.answer(204)

        def answer(self, status, text=""):
            self.send_response(status)
            if status != 204:
                self.send_header("content-length", str(len(text.encode())))
            self.end_headers()
            if status != 204:
                self.wfile.write(text.encode())

        def log_message(self, *args):
            pass

    host, _, port = os.environ.get("ADDR", "127.0.0.1:8000").rpartition(":")
    print("ouvindo em", f"{host}:{port}", flush=True)
    ThreadingHTTPServer((host, int(port)), Receiver).serve_forever()


if __name__ == "__main__":
    # O seu código entra aqui.
    listen(lambda event: print("recebido", event["id"], event["type"], flush=True))
