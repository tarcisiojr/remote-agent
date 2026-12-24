"""Servidor de código simulado: a parte da API do GitLab que os cenários usam e
os repositórios git de REPOS, servidos por HTTPS. Em github.example.com, responde
como um GitHub Enterprise. Os quadros e as issues dos dois estão em quadros.py, os
MRs e PRs que o revisor lê, em revisoes.py, o CI, em pipelines.py, as
autorizações, em oauth.py, o provedor de login, em identidades.py, e o GitHub App
instalado, em instalacoes.py.

Cada token é uma conta: "token-ana" entra como "ana". O que a plataforma escreve
fica guardado em /recebido, as imagens, em /imagens, e a conta de cada leitura do git,
em /leituras, para o teste conferir.

Também recebe webhooks de saída, em /hooks/<nome>, e os lista em /entregas. A
primeira entrega de um nome que começa com "instavel" é recusada com 500. Os servidores
MCP dos cenários estão em mcp.py, os que pedem o login de cada pessoa, em mcp_login.py, e
os de chat, em conversas.py.
"""
import base64
import email
import json
import os
import ssl
import subprocess
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, unquote, urlsplit

import conversas
import identidades
import instalacoes
import mcp
import mcp_login
import oauth
import pipelines
import quadros
import revisoes

ROOT = "/repos"
REPOS = ("acme/api", "ana/site")
# Só dos cenários do quadro e da fila, que mandam os próprios webhooks: dois em
# subgrupo, no GitLab, e um no GitHub.
BOARD_REPOS = ("acme/apps/loja", "acme/apps/fila", "acme/portal")
GIT_REPOS = REPOS + BOARD_REPOS + revisoes.REPOS + pipelines.REPOS + instalacoes.REPOS
MAX_BODY = 32 << 20
received = []
reads = []
uploads = []
deliveries = []
lock = threading.Lock()


def create_repo(path):
    owner = path.split("/")[0]
    work = "/tmp/semente-" + path.replace("/", "-")
    git = ["git", "-c", "user.name=Acme", "-c", "user.email=acme@example.com"]
    subprocess.run(["git", "init", "-q", "-b", "main", work], check=True)
    with open(f"{work}/LEIAME.md", "w") as f:
        f.write(f"repositório da {owner}\n")
    subprocess.run([*git, "-C", work, "add", "."], check=True)
    subprocess.run([*git, "-C", work, "commit", "-qm", "docs: leia-me"], check=True)
    os.makedirs(os.path.dirname(f"{ROOT}/{path}"), exist_ok=True)
    subprocess.run(["git", "clone", "-q", "--bare", work, f"{ROOT}/{path}.git"], check=True)
    subprocess.run(["git", "-C", f"{ROOT}/{path}.git", "config", "uploadpack.allowFilter", "true"], check=True)


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def reply(self, status, body=b"", content_type="application/json", headers=()):
        if not isinstance(body, bytes):
            body = json.dumps(body).encode()
        self.send_response(status)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(body)))
        for name, value in headers:
            self.send_header(name, value)
        self.end_headers()
        self.wfile.write(body)

    def read_body(self):
        if self.headers.get("Transfer-Encoding", "").lower() == "chunked":
            body = b""
            while size := int(self.rfile.readline().split(b";")[0], 16):
                body += self.rfile.read(size)
                self.rfile.readline()
            self.rfile.readline()
            return body
        return self.rfile.read(min(int(self.headers.get("Content-Length") or 0), MAX_BODY))

    def api(self, method, path, query, body):
        token = self.headers.get("Authorization", "").removeprefix("Bearer ")
        who = oauth.account(token)
        if not who or path == "/personal_access_tokens/self" and not token.startswith("token-"):
            return self.reply(401, {"message": "401 Unauthorized"})
        if method == "GET" and path == "/user":
            return self.reply(200, {"username": who})
        if method == "GET" and path == "/projects":
            term = parse_qs(query).get("search", [""])[0].lower()
            return self.reply(200, [{"path_with_namespace": repo} for repo in REPOS if term in repo])
        if method == "POST" and path.endswith("/uploads"):
            return self.upload(unquote(path).split("/", 2)[2].removesuffix("/uploads"), body)
        data = json.loads(body or b"{}")
        with quadros.lock:
            answer = pipelines.gitlab(method, path, query, data, who) or revisoes.gitlab(method, path, query, data, who) or quadros.gitlab(method, path, query, data, who)
        if answer:
            return self.reply(*answer)
        if method == "GET" and unquote(path).removeprefix("/projects/") in REPOS:
            return self.reply(200, {"default_branch": "main"})
        if method in ("POST", "PUT"):
            with lock:
                received.append({"method": method, "path": unquote(path), "body": data})
            return self.reply(201, {"iid": 1, "web_url": "https://git.example.com/acme/api/-/merge_requests/1"})
        return self.reply(404, {"message": "404 Not Found"})

    def upload(self, project, body):
        """Recebe um arquivo como o GitLab: o endereço devolvido só vale num comentário do projeto."""
        form = email.message_from_bytes(b"Content-Type: " + self.headers["Content-Type"].encode() + b"\r\n\r\n" + body)
        file = next(p for p in form.get_payload() if p.get_param("name", header="content-disposition") == "file")
        url = f"/uploads/{os.urandom(16).hex()}/{file.get_filename()}"
        with lock:
            uploads.append({"project": project, "url": url, "start": file.get_payload(decode=True)[:8].hex()})
        self.reply(201, {"alt": "imagem", "url": url})

    def github(self, method, path, query, body):
        token = self.headers.get("Authorization", "").removeprefix("Bearer ")
        account, data = oauth.account(token), json.loads(body or b"{}")
        if token.startswith("ghs_"):
            project = "/".join(path.removeprefix("/api/v3/repos/").split("/")[:2])
            refused, account = instalacoes.account(token, project, ("metadata", "read") if method == "GET" else ("pull_requests", "write"))
            if not account:
                return self.reply(refused, {"message": "Resource not accessible by integration"})
        if not account:
            return self.reply(401, {"message": "Bad credentials"})
        with quadros.lock:
            if path == "/api/graphql":
                answer = revisoes.graphql(data["query"], data.get("variables")) or quadros.graphql(data["query"], data["variables"], account)
                return self.reply(200, {"data": answer})
            path = path.removeprefix("/api/v3")
            found = instalacoes.github(method, path, data, account) or pipelines.github(method, path, query, data, account) or revisoes.github(method, path, data, account)
            status, answer, *more = found or quadros.github(method, path, data, account)
        # O token de um App não tem escopos: o que ele pode está na instalação.
        scopes = [("X-OAuth-Scopes", "repo, project, workflow")] if token.startswith("token-") else []
        self.reply(status, answer, headers=[*scopes, *(more[0] if more else [])])

    def git_account(self, url):
        """A conta do token que veio na senha: vazia sem credencial, e None se ela não vale."""
        encoded = self.headers.get("Authorization", "").removeprefix("Basic ")
        token = base64.b64decode(encoded).decode().partition(":")[2]
        if token.startswith("ghs_"):
            push = "git-receive-pack" in url.path + url.query
            repo = url.path.split(".git/")[0].strip("/")
            return instalacoes.account(token, repo, ("contents", "write" if push else "read"))[1]
        return token and (oauth.account(token) or None)

    def git(self, method, url, body):
        """Repassa ao git-http-backend, o CGI que vem com o git."""
        account = self.git_account(url)
        if account is None:
            return self.reply(401, b"", "text/plain", [("WWW-Authenticate", 'Basic realm="git"')])
        with lock:
            reads.append({"repo": url.path.split(".git/")[0].strip("/"), "account": account})
        env = {
            "PATH": os.environ["PATH"], "GIT_PROJECT_ROOT": ROOT, "GIT_HTTP_EXPORT_ALL": "1",
            "REQUEST_METHOD": method, "PATH_INFO": url.path, "QUERY_STRING": url.query,
            "CONTENT_TYPE": self.headers.get("Content-Type", ""), "CONTENT_LENGTH": str(len(body)),
            "HTTP_CONTENT_ENCODING": self.headers.get("Content-Encoding", ""),
            "GIT_PROTOCOL": self.headers.get("Git-Protocol", ""), "REMOTE_USER": "acme", "REMOTE_ADDR": "127.0.0.1",
        }
        out = subprocess.run(["git", "http-backend"], input=body, env=env, capture_output=True).stdout
        head, _, content = out.partition(b"\r\n\r\n")
        headers = dict(line.split(": ", 1) for line in head.decode().split("\r\n") if ": " in line)
        status = int(headers.pop("Status", "200").split()[0])
        content_type = headers.pop("Content-Type", "text/plain")
        self.reply(status, content, content_type, headers.items())

    def hook(self, name, body):
        with lock:
            first = all(d["name"] != name for d in deliveries)
            headers = {k.lower(): v for k, v in self.headers.items()}
            deliveries.append({"name": name, "headers": headers, "body": body.decode()})
        self.reply(500 if first and name.startswith("instavel") else 204)

    def handle_any(self):
        url, body = urlsplit(self.path), self.read_body()
        if url.path == "/healthz":
            self.reply(200, {"ok": True})
        elif url.path == "/recebido":
            with lock:
                self.reply(200, received)
        elif url.path == "/leituras":
            with lock:
                self.reply(200, reads)
        elif url.path == "/imagens":
            with lock:
                self.reply(200, uploads)
        elif url.path == "/entregas":
            with lock:
                self.reply(200, deliveries)
        elif self.command == "POST" and url.path.startswith("/hooks/"):
            self.hook(url.path.removeprefix("/hooks/"), body)
        elif url.path == "/pedidos-mcp":
            self.reply(200, mcp.seen())
        elif url.path.startswith("/mcp/"):
            self.reply(*mcp.server(self.command, url.path.removeprefix("/mcp/"), self.headers, body))
        elif self.command == "POST" and url.path.startswith("/servidores-mcp/"):
            self.reply(200, mcp.act(url.path.removeprefix("/servidores-mcp/"), json.loads(body)))
        elif self.command == "POST" and url.path.startswith("/logins-mcp/"):
            self.reply(200, mcp_login.act(url.path.removeprefix("/logins-mcp/"), json.loads(body)))
        elif self.command == "POST" and url.path.startswith("/quadros/"):
            self.reply(200, quadros.act(url.path.removeprefix("/quadros/"), json.loads(body)))
        elif self.command == "POST" and url.path.startswith("/revisoes/"):
            self.reply(200, revisoes.act(url.path.removeprefix("/revisoes/"), json.loads(body)))
        elif self.command == "POST" and url.path.startswith("/pipelines/"):
            self.reply(200, pipelines.act(url.path.removeprefix("/pipelines/"), json.loads(body)))
        elif url.path.startswith("/logs/"):
            self.reply(*pipelines.stored_log(url.path, self.headers))
        elif self.command == "POST" and url.path.startswith("/autorizacoes/"):
            self.reply(200, oauth.act(url.path.removeprefix("/autorizacoes/"), json.loads(body)))
        elif self.command == "POST" and url.path.startswith("/instalacoes/"):
            self.reply(200, instalacoes.act(url.path.removeprefix("/instalacoes/"), json.loads(body)))
        elif self.command == "POST" and url.path.startswith("/identidades/"):
            self.reply(200, identidades.act(url.path.removeprefix("/identidades/"), json.loads(body)))
        elif url.path == "/conversas":
            self.reply(200, conversas.seen())
        elif self.command == "POST" and url.path == "/conversas/chave":
            self.reply(200, conversas.add_key(json.loads(body)))
        elif answer := conversas.server(self.command, url.path, self.headers, body):
            self.reply(*answer)
        elif answer := mcp_login.server(self.command, url.path, self.headers, body):
            self.reply(*answer)
        elif answer := identidades.server(self.command, url.path, self.headers, body):
            self.reply(*answer)
        elif answer := instalacoes.server(self.command, self.headers.get("Host", ""), url.path, self.headers, body):
            self.reply(*answer)
        elif answer := oauth.server(self.command, self.headers.get("Host", ""), url.path, self.headers, body):
            self.reply(*answer)
        elif url.path.startswith(("/api/v3/", "/api/graphql")):
            self.github(self.command, url.path, url.query, body)
        elif url.path.startswith("/api/v4/"):
            self.api(self.command, url.path.removeprefix("/api/v4"), url.query, body)
        elif url.path.startswith(tuple(f"/{repo}.git/" for repo in GIT_REPOS)):
            self.git(self.command, url, body)
        else:
            self.reply(404, {"message": "404 Not Found"})

    do_GET = do_POST = do_PUT = do_PATCH = do_DELETE = handle_any


for repo in GIT_REPOS:
    create_repo(repo)
server = ThreadingHTTPServer(("", 443), Handler)
context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
context.load_cert_chain("/scm/tls.crt", "/scm/tls.key")
server.socket = context.wrap_socket(server.socket, server_side=True)
server.serve_forever()
