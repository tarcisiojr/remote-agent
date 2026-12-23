"""Um cliente de WebSocket só com a biblioteca padrão, para os testes acompanharem um
terminal como o navegador."""
import base64
import os
import socket
import struct
import threading
import time


class Terminal:
    """Abre path e guarda o que chega, com a hora. Uma recusa levanta ConnectionError."""

    def __init__(self, path, cookies, host="localhost", port=18080):
        self.frames, self.closed, self.code = [], None, None
        self.sock = socket.create_connection((host, port), timeout=15)
        key = base64.b64encode(os.urandom(16)).decode()
        cookie = "; ".join(f"{c.name}={c.value}" for c in cookies)
        self.sock.sendall((f"GET {path} HTTP/1.1\r\nHost: {host}:{port}\r\nOrigin: http://{host}:{port}\r\nConnection: Upgrade\r\n"
                           f"Upgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: {key}\r\nCookie: {cookie}\r\n\r\n").encode())
        self.file = self.sock.makefile("rb")
        status = self.file.readline().decode()
        while self.file.readline() not in (b"\r\n", b""):
            pass
        if " 101 " not in status:
            self.sock.close()
            raise ConnectionError(status.strip() or "sem resposta")
        self.sock.settimeout(None)
        threading.Thread(target=self._read, daemon=True).start()

    def _read(self):
        try:
            while head := self.file.read(2):
                size = head[1] & 127
                if size > 125:
                    size = struct.unpack(">H" if size == 126 else ">Q", self.file.read(2 if size == 126 else 8))[0]
                data, kind = self.file.read(size), head[0] & 15
                if kind == 9:
                    self._send(10, data)
                elif kind == 8:
                    self.code = struct.unpack(">H", data[:2])[0] if data else 1005
                    break
                elif kind in (0, 1, 2):
                    self.frames.append((time.time(), data))
        except OSError:
            pass
        self.closed = time.time()

    def _send(self, kind, data):
        mask = os.urandom(4)
        body = bytes(b ^ mask[i % 4] for i, b in enumerate(data))
        size = bytes([128 | len(data)]) if len(data) < 126 else bytes([128 | 126]) + struct.pack(">H", len(data))
        self.sock.sendall(bytes([128 | kind]) + size + mask + body)

    def close(self):
        self.sock.close()
