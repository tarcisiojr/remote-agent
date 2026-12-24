"""Testes do backup dentro da própria imagem: um Postgres e o age de verdade, e um
cofre simulado que falha na hora escolhida. Uso: make backup-check.
"""
import contextlib
import http.server
import json
import os
import pathlib
import shutil
import signal
import subprocess
import sys
import tempfile
import threading
import unittest
import unittest.mock

import ajustes
import backup
import banco
import cofre
import pacote
from erros import Falha

SENHA = "senha-do-banco-c4f1"
TOKEN = "token-do-cofre-9a2e"
AGENTE = "chave-dos-agentes-51d0"
SEGREDOS = {
    "users/ana/env": {"REGIAO": "valor que só o cofre guarda"},
    "users/ana/gitlab": {"baseUrl": "https://git.example.com", "token": "token-ana-5b1c", "username": "ana"},
    "login/google": {"clientSecret": "segredo-do-google-ç-31ee"},
    "second-factor/fac-1": {"user": "ana", "secret": "CHAVEDOSEGUNDOFATOR234567"},
}
SIGILOSOS = [SENHA, TOKEN, AGENTE, "valor que só o cofre guarda", "token-ana-5b1c", "segredo-do-google", "CHAVEDOSEGUNDOFATOR234567", "titulo-da-sandbox-e0d9"]


class CofreSimulado(http.server.ThreadingHTTPServer):
    """A parte da API KV v2 que o backup usa."""

    daemon_threads = True

    def __init__(self, dados=None):
        super().__init__(("127.0.0.1", 0), Pedido)
        self.dados = dict(dados or {})
        self.renovado = False
        self.antes = lambda metodo, caminho: None  # devolve um status para falhar
        threading.Thread(target=self.serve_forever, args=(0.02,), daemon=True).start()

    @property
    def url(self):
        return f"http://127.0.0.1:{self.server_port}"

    def falhar(self, metodo, depois_de, vezes=10**6, acao=lambda: None):
        """A partir do pedido seguinte a depois_de, tudo falha, por algumas vezes."""
        conta = {"certos": 0, "falhas": 0}

        def antes(recebido, _caminho):
            if conta["certos"] < depois_de:
                conta["certos"] += recebido == metodo
                return None
            if conta["falhas"] >= vezes or (conta["falhas"] == 0 and recebido != metodo):
                return None
            conta["falhas"] += 1
            acao()
            return 503

        self.antes = antes


class Pedido(http.server.BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def responder(self, status, corpo):
        corpo = json.dumps(corpo, ensure_ascii=False).encode()
        self.send_response(status)
        self.send_header("Content-Length", str(len(corpo)))
        self.end_headers()
        with contextlib.suppress(OSError):
            self.wfile.write(corpo)

    def atender(self):
        corpo = self.rfile.read(int(self.headers.get("Content-Length") or 0))
        dados = self.server.dados
        if self.headers.get("X-Vault-Token") != TOKEN:
            return self.responder(403, {"errors": ["permission denied"]})
        if self.path == "/v1/auth/token/renew-self":
            self.server.renovado = True
            return self.responder(200, {"auth": {}})
        tipo, _, caminho = self.path.removeprefix("/v1/secret/").partition("/remote-agents/")
        if status := self.server.antes(self.command, caminho):
            return self.responder(status, {"errors": ["fora do ar"]})
        if self.command == "LIST" and tipo == "metadata":
            filhos = {c[len(caminho):].partition("/") for c in dados if c.startswith(caminho)}
            nomes = sorted({nome + barra for nome, barra, _ in filhos})
            return self.responder(200, {"data": {"keys": nomes}}) if nomes else self.responder(404, {"errors": []})
        if self.command == "GET" and tipo == "data":
            return self.responder(200, {"data": {"data": dados[caminho]}}) if caminho in dados else self.responder(404, {"errors": []})
        if self.command == "POST" and tipo == "data":
            dados[caminho] = json.loads(corpo)["data"]
            return self.responder(200, {"data": {"version": 1}})
        if self.command == "DELETE" and tipo == "metadata":
            dados.pop(caminho, None)
            return self.responder(200, {"data": None})
        self.responder(404, {"errors": ["no handler for route"]})

    do_GET = do_POST = do_DELETE = do_LIST = atender


def comando(*args, **opcoes):
    return subprocess.run(args, check=True, capture_output=True, text=True, **opcoes).stdout


def setUpModule():
    global BASE, CHAVES
    BASE = pathlib.Path(tempfile.mkdtemp())
    (BASE / "senha").write_text(SENHA)
    comando("initdb", "-D", BASE / "pg", "-U", "ra", "--pwfile", BASE / "senha", "--auth-host=scram-sha-256", "--no-sync")
    comando("pg_ctl", "-D", BASE / "pg", "-w", "-l", BASE / "pg.log", "-o", f"-k {BASE} -c fsync=off -c max_connections=30", "start")
    CHAVES = []
    for nome in ("chave", "outra"):
        comando("age-keygen", "-o", BASE / nome)
        CHAVES.append(comando("age-keygen", "-y", BASE / nome).strip())
    sql("postgres", "CREATE DATABASE origem")
    for migracao in sorted((pathlib.Path(backup.__file__).parent / "migrations").glob("*.sql")):
        sql("origem", migracao.read_text())
    sql("origem", """
        CREATE TABLE schema_migrations (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now());
        INSERT INTO users (id, subject, email, name, role) VALUES ('00000000-0000-0000-0000-000000000001', 'ana', 'ana@example.com', 'Ana', 'dev');
        INSERT INTO sandboxes (id, owner_id, blueprint, state, title)
        VALUES ('sbx1', '00000000-0000-0000-0000-000000000001', 'linux', 'running', 'titulo-da-sandbox-e0d9');
        INSERT INTO audit_log (actor_id, actor, action, target) SELECT 'ana', 'Ana', 'teste', n::text FROM generate_series(1, 200) n;""")
    for nome in backup.migracoes_do_codigo():
        sql("origem", f"INSERT INTO schema_migrations (name) VALUES ('{nome}')")


def tearDownModule():
    comando("pg_ctl", "-D", BASE / "pg", "-m", "immediate", "stop")
    shutil.rmtree(BASE)


def sql(nome, texto):
    return comando("psql", "-XqAt", "-v", "ON_ERROR_STOP=1", "-h", BASE, "-U", "ra", nome, input=texto).splitlines()


def url(nome):
    return f"postgres://ra:{SENHA}@127.0.0.1:5432/{nome}?sslmode=disable&pool_max_conns=4"


def retrato(nome):
    """O conteúdo do banco, para comparar, menos as sandboxes: a restauração mexe nelas."""
    texto = comando("pg_dump", "-h", BASE, "-U", "ra", "--no-owner", "--exclude-table-data=sandboxes", nome)
    return [linha for linha in texto.splitlines() if not linha.startswith(("\\restrict", "\\unrestrict"))]


class Caso(unittest.TestCase):
    maxDiff = 2000

    def setUp(self):
        self.pasta = pathlib.Path(tempfile.mkdtemp(dir=BASE))
        self.origem = self.novo_cofre(SEGREDOS)
        self.destino = self.novo_cofre()
        sql("postgres", "DROP DATABASE IF EXISTS destino")
        sql("postgres", "CREATE DATABASE destino")

    def novo_cofre(self, dados=None):
        servidor = CofreSimulado(dados)
        self.addCleanup(servidor.server_close)
        self.addCleanup(servidor.shutdown)
        return servidor

    def abrir(self, args, nome, servidor):
        env = {**os.environ, "CP_DATABASE_URL": url(nome), "CP_OPENBAO_URL": servidor.url, "OPENBAO_TOKEN": TOKEN, "BACKUP_RECIPIENT": CHAVES[0]}
        return subprocess.Popen([sys.executable, backup.__file__, *map(str, args)], env=env, text=True, cwd=self.pasta,
                                stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)

    def rodar(self, *args, nome="destino", servidor=None, codigo=0, entrada="", agente=AGENTE):
        with unittest.mock.patch.dict(os.environ, AGENT_KEY=agente):
            processo = self.abrir(args, nome, servidor or self.destino)
        saida, _ = processo.communicate(entrada, timeout=90)
        self.assertEqual(processo.returncode, codigo, saida)
        self.assertNotIn("Traceback", saida)
        for sigilo in SIGILOSOS:
            self.assertNotIn(sigilo, saida)
        return saida

    def criar(self, nome="origem", **opcoes):
        self.rodar("criar", "--pasta", self.pasta, nome=nome, servidor=opcoes.pop("servidor", self.origem), **opcoes)
        return next(self.pasta.glob("*.tar.age"))

    def restaurar(self, arquivo, *args, chave="chave", **opcoes):
        return self.rodar("restaurar", arquivo, "--identidade", BASE / chave, *args, **opcoes)

    def assert_vazio(self):
        self.assertEqual(self.destino.dados, {})
        self.assertEqual(banco.Banco(url("destino")).objetos(), 0)

    def assert_nada_em_claro(self):
        """Nem no pacote, nem em arquivo que o teste não tenha escrito."""
        for raiz in {BASE, pathlib.Path(tempfile.gettempdir())}:
            for arquivo in raiz.rglob("*"):
                if BASE / "pg" in arquivo.parents or arquivo == BASE / "senha" or not arquivo.is_file():
                    continue
                conteudo = arquivo.read_bytes()
                for sigilo in SIGILOSOS:
                    self.assertNotIn(sigilo.encode(), conteudo, arquivo)


class IdaEVolta(Caso):
    def test_restaura_tudo_num_destino_vazio(self):
        arquivo = self.criar()
        self.assertTrue(self.origem.renovado)
        self.assertEqual(arquivo.stat().st_mode & 0o777, 0o600)
        self.assertEqual([f.name for f in self.pasta.iterdir()], [arquivo.name])
        saida = self.rodar("verificar", arquivo, "--identidade", BASE / "chave")
        self.assertIn(f"{len(SEGREDOS)} segredos", saida)
        self.assertIn("AGENT_KEY", saida)
        self.assert_vazio()  # verificar não restaura

        self.restaurar(arquivo)
        self.assertEqual(self.destino.dados, SEGREDOS)
        self.assertEqual(retrato("destino"), retrato("origem"))
        self.assert_nada_em_claro()

    def test_o_pacote_abre_sem_esta_ferramenta(self):
        arquivo = self.criar()
        self.addCleanup(shutil.rmtree, self.pasta)  # aqui, os dados ficam em claro
        roteiro = 'age -d -i "$1" "$2" | tar -x -C "$3" && cat "$3"/banco/* | pg_restore --list'
        saida = comando("sh", "-c", roteiro, "sh", BASE / "chave", arquivo, self.pasta)
        self.assertIn("TABLE DATA public sandboxes", saida)
        self.assertEqual(json.loads((self.pasta / "cofre.json").read_text()), SEGREDOS)

    def test_valor_de_variavel_de_time_ou_de_repositorio_nao_entra_no_pacote(self):
        self.origem.dados["variables/var-1"] = {"value": "segredo-do-time-77aa"}
        self.origem.dados["mcp/mcp-1"] = {"headers": {"Authorization": "Bearer segredo-do-servidor"}}
        self.origem.dados["recordings/key"] = {"key": "chave-das-gravacoes"}
        self.origem.dados["chat/slack"] = {"signingSecret": "segredo-do-canal", "botToken": "xoxb-1"}
        arquivo = self.criar()
        self.addCleanup(shutil.rmtree, self.pasta)  # aqui, os dados ficam em claro
        comando("sh", "-c", 'age -d -i "$1" "$2" | tar -x -C "$3"', "sh", BASE / "chave", arquivo, self.pasta)
        self.assertEqual(json.loads((self.pasta / "cofre.json").read_text()), SEGREDOS)
        # E a que o destino tinha perde a linha no banco: o valor sai do cofre também.
        self.destino.dados = {"variables/var-2": {"value": "outro"}}
        self.restaurar(arquivo, "--substituir")
        self.assertEqual(self.destino.dados, SEGREDOS)

    def test_copia_o_banco_antes_do_cofre(self):
        # O provedor de login nasce quando o backup já lê o cofre: sobra o segredo,
        # e nunca o registro sem ele.
        def nascer(metodo, _caminho):
            self.origem.dados["login/novo"] = {"clientSecret": "x"}
            if not sql("origem", "SELECT 1 FROM login_providers"):
                sql("origem", "INSERT INTO login_providers (id, name, kind, issuer_url, client_id, enabled) VALUES ('novo', 'N', 'oidc', 'https://sso.example.com', 'c', true)")

        self.addCleanup(sql, "origem", "DELETE FROM login_providers")
        self.origem.antes = nascer
        self.restaurar(self.criar())
        self.assertIn("login/novo", self.destino.dados)
        self.assertEqual(sql("destino", "SELECT count(*) FROM login_providers"), ["0"])

    def test_nenhum_segredo_na_linha_de_comando(self):
        vistos = []

        def espiar(_metodo, _caminho):
            for processo in pathlib.Path("/proc").glob("[0-9]*/cmdline"):
                with contextlib.suppress(OSError):
                    vistos.append(processo.read_bytes().decode(errors="replace").replace("\0", " "))

        self.origem.antes = self.destino.antes = espiar
        self.restaurar(self.criar())
        self.assertTrue(any("age" in v for v in vistos) and any("psql" in v for v in vistos), "a espiada não viu os processos")
        for sigilo in SIGILOSOS:
            self.assertFalse([v for v in vistos if sigilo in v], sigilo)

    def test_substituir_troca_tudo_e_apaga_o_que_sobra(self):
        arquivo = self.criar()
        sql("destino", "CREATE TABLE antiga (id bigserial); CREATE TABLE users (id int); CREATE VIEW v AS SELECT * FROM users; CREATE SEQUENCE solta")
        self.destino.dados = {"users/velho/env": {"A": "1"}, "users/ana/env": {"REGIAO": "outra"}}
        self.restaurar(arquivo, "--substituir")
        self.assertEqual(self.destino.dados, SEGREDOS)
        self.assertEqual(retrato("destino"), retrato("origem"))

    def test_lista_as_sandboxes_sem_par(self):
        saida = self.rodar("sandboxes", nome="origem", entrada="sbx2\n")
        self.assertRegex(saida, r"só no banco.*: 1\n  sbx1\n")
        self.assertRegex(saida, r"só no Docker.*: 1\n  sbx2\n")


ANA = "00000000-0000-0000-0000-000000000001"
BIA = "00000000-0000-0000-0000-000000000002"
VELHO = "now() - interval '30 days'"


class EstadoAntigo(Caso):
    """Os workspaces não voltam no tempo: o banco restaurado não pode levar o control plane a apagá-los."""

    def setUp(self):
        super().setUp()
        self.addCleanup(sql, "origem", "DELETE FROM web_sessions; DELETE FROM second_factors; DELETE FROM recovery_codes; DELETE FROM login_steps; DELETE FROM blueprint_runs; DELETE FROM blueprint_upkeep; DELETE FROM blueprint_versions; DELETE FROM image_leftovers; DELETE FROM workspace_leftovers; DELETE FROM image_cleanup; INSERT INTO image_cleanup DEFAULT VALUES; DELETE FROM triggers; DELETE FROM repo_bases; DELETE FROM git_connections; DELETE FROM code_apps; DELETE FROM api_tokens; DELETE FROM webhooks; DELETE FROM webhook_policy; DELETE FROM data_retention; DELETE FROM network_lists; DELETE FROM network_grants; DELETE FROM network_requests; DELETE FROM network_identity; DELETE FROM variables; DELETE FROM mcp_servers; DELETE FROM chat_channels; DELETE FROM chat_messages; DELETE FROM login_groups; DELETE FROM directory_groups; UPDATE users SET role = 'dev'; DELETE FROM directories; DELETE FROM directory_users; DELETE FROM teams; DELETE FROM session_recordings; DELETE FROM splits; DELETE FROM sandboxes WHERE id <> 'sbx1'; DELETE FROM users WHERE subject = 'bia'")
        sql("origem", f"""
            INSERT INTO triggers (id, owner_id, repo_url, label, blueprint, permission_mode, secret_hash, provider, warm, next_run_at) VALUES
              ('trg-issue', '{ANA}', 'https://git.example.com/acme/api', 'agent', 'linux', 'plan', 'h', 'github', 1, NULL),
              ('trg-agenda', '{ANA}', '', '', 'linux', 'plan', '', 'schedule', 0, {VELHO});
            INSERT INTO sandboxes (id, owner_id, blueprint, state, provider_ref, pool, updated_at) VALUES
              ('suspensa', '{ANA}', 'linux', 'suspended', 'c1', '', {VELHO}), ('ligada', '{ANA}', 'linux', 'running', 'c2', '', {VELHO}),
              ('apagando', '{ANA}', 'linux', 'deleting', 'c3', '', {VELHO}), ('criando', '{ANA}', 'linux', 'provisioning', '', '', {VELHO}),
              ('falhou', '{ANA}', 'linux', 'failed', '', '', {VELHO}), ('reserva', '{ANA}', 'linux', 'suspended', 'c4', 'trg-issue', {VELHO}),
              ('teste', '{ANA}', 'linux', 'running', 'c5', 'test:run-1', {VELHO}),
              ('revisor', '{ANA}', 'linux', 'running', 'c6', 'review:rev-1', {VELHO}), ('de-fork', '{ANA}', 'linux', 'running', 'c7', 'review:fork:rev-3', {VELHO});
            UPDATE triggers SET review = '{{"everyPush": true}}' WHERE id = 'trg-issue';
            UPDATE triggers SET own_variables = '{{"mode": "all"}}';
            UPDATE sandboxes SET own_variables = '{{"mode": "named", "names": ["CHAVE"]}}', freed_variables = '{{OUTRA}}' WHERE id IN ('ligada', 'reserva');
            INSERT INTO reviews (id, repo, iid, trigger_id, state, head, reviewed, sandbox_id, deadline, version, data, updated_at) VALUES
              ('rev-1', 'git.example.com/acme/api', 1, 'trg-issue', 'running', 'b', 'a', 'revisor', {VELHO}, 3, '{{"note": "9", "next": "c", "retryAt": "2020-01-01T00:00:00Z", "noBudget": true, "change": {{}}}}', {VELHO}),
              ('rev-2', 'git.example.com/acme/api', 2, 'trg-issue', 'done', 'a', 'a', '', NULL, 5, '{{"note": "8"}}', {VELHO});
            INSERT INTO blueprint_versions (blueprint_id, version, devcontainer, status, needs_test) VALUES
              ('linux', 1, '{{}}', 'ready', true), ('linux', 2, '{{}}', 'testing', true);
            INSERT INTO blueprint_runs (id, blueprint_id, kind, reason, state, state_at, responsible_id, created_at, finished_at) VALUES
              ('run-0', 'linux', 'test', 'edit', 'done', {VELHO}, '{ANA}', {VELHO}, {VELHO}), ('run-1', 'linux', 'test', 'edit', 'testing', {VELHO}, '{ANA}', {VELHO}, NULL);
            INSERT INTO blueprint_upkeep (blueprint_id, test, refresh, cron, time_zone, next_run_at, on_fix, workspace, responsible_id) VALUES
              ('linux', true, true, '0 3 * * 0', 'UTC', {VELHO}, true, true, '{ANA}');
            INSERT INTO workspace_leftovers (volume, since) VALUES ('ra-tpl-api-1', {VELHO});
            INSERT INTO tasks (id, trigger_id, owner_id, sandbox_id, session, project, issue_iid, branch, state) VALUES
              ('abrindo', 'trg-issue', '{ANA}', 'ligada', '', 'acme/api', 1, 'a', 'starting'), ('pronta', 'trg-issue', '{ANA}', 'suspensa', 's', 'acme/api', 2, 'b', 'done'),
              ('agendada', 'trg-agenda', '{ANA}', 'ligada', 's', 'Agendada', 0, 'c', 'running'), ('na-fila', 'trg-issue', '{ANA}', '', '', 'acme/api', 3, 'd', 'waiting'), ('na-fila-antes', 'trg-issue', '{ANA}', '', '', 'acme/api', 4, 'e', 'waiting');
            UPDATE tasks SET pending = 'faça', waiting_since = {VELHO} WHERE state = 'waiting';
            UPDATE tasks SET waiting_since = waiting_since - interval '1 hour' WHERE id = 'na-fila-antes';
            UPDATE triggers SET fix = '{{"attempts": 2}}' WHERE id = 'trg-issue';
            INSERT INTO change_fixes (id, task_id, iid, branch, state, attempts, check_at, version, data) VALUES
              ('fix-1', 'pronta', 1, 'b', 'sending', 1, {VELHO}, 3, '{{"undo": {{}}, "url": "https://git.example.com/1"}}'),
              ('fix-2', 'pronta', 2, 'b', 'done', 2, NULL, 5, '{{"detail": "fechado"}}');
            INSERT INTO splits (id, owner_id, state, open, version, data) VALUES
              ('spl-1', '{ANA}', 'running', true, 3, '{{"variables": {{"mode": "all"}}, "parts": [{{"key": "p1", "state": "running"}}, {{"key": "p2", "state": "done"}}], "join": {{"key": "join", "state": "waiting"}}}}'),
              ('spl-2', '{ANA}', 'proposed', false, 1, '{{"variables": {{"mode": "none"}}, "parts": []}}'), ('spl-3', '{ANA}', 'canceled', true, 4, '{{"parts": []}}');
            UPDATE sandboxes SET work = 'clean', agreed_keep = 604800, keep_on_since = {VELHO}, suspended_at = {VELHO}, delete_at = {VELHO}, notice_at = {VELHO}, notice_sent = true, pinned = true WHERE id = 'suspensa';
            INSERT INTO repo_bases VALUES ('ra-base-1', '{ANA}', 'git.example.com/acme/api', 'linux', {VELHO}, {VELHO});
            INSERT INTO code_apps (id, provider, base_url, client_id) VALUES ('app-1', 'gitlab', 'https://git.example.com', 'id');
            INSERT INTO git_connections (id, owner_id, provider, name, base_url, username, repositories, auth, app_id, reconnect) VALUES
              ('con-token', '{ANA}', 'gitlab', 'Token', 'https://git.example.com', 'ana', '{{"all": true, "only": []}}', 'token', '', ''),
              ('con-oauth', '{ANA}', 'gitlab', 'Autorizada', 'https://git.example.com', 'ana', '{{"all": true, "only": []}}', 'oauth', 'app-1', ''),
              ('con-parada', '{ANA}', 'gitlab', 'Parada', 'https://git.example.com', 'ana', '{{"all": true, "only": []}}', 'oauth', 'app-0', 'app_gone');
            INSERT INTO teams (id, name, policy) VALUES ('time-robo', 'Robôs', '{{}}');
            INSERT INTO login_groups (provider, claim, admin_group, problem, problem_at) VALUES ('sso', 'groups', 'chefia', 'x', {VELHO});
            INSERT INTO login_group_links (provider, group_name, team_id, role) VALUES ('sso', 'robos', 'time-robo', 'maintainer');
            INSERT INTO git_connections (id, team_id, provider, name, base_url, username, repositories, auth, app_id, installation_id) VALUES
              ('con-app', 'time-robo', 'github', 'App', 'https://github.example.com', 'acme-agentes[bot]', '{{"all": false, "only": ["github.example.com/acme/api"]}}', 'installation', 'app-1', 77);
            INSERT INTO api_tokens (id, owner_id, name, token_hash, hint, scopes, created_at, expires_at)
              VALUES ('tok-1', '{ANA}', 'CI', 'h', 'abcd', '{{tasks:read}}', {VELHO}, now() + interval '30 days');
            INSERT INTO web_sessions (token_hash, id, user_id, created_at, expires_at)
              VALUES ('w', 'lgn-1', '{ANA}', now(), now() + interval '12 hours');
            INSERT INTO second_factors (id, user_id, kind, created_at, confirmed_at, last_step) VALUES
              ('fac-1', '{ANA}', 'totp', {VELHO}, {VELHO}, 59000000), ('fac-2', '{ANA}', 'totp', {VELHO}, NULL, 0);
            INSERT INTO recovery_codes (user_id, code_hash) VALUES ('{ANA}', 'h1');
            INSERT INTO login_steps (token_hash, user_id, setup, expires_at) VALUES ('p', '{ANA}', false, now() + interval '5 minutes');
            INSERT INTO users (id, subject, email, name, role) VALUES ('{BIA}', 'bia', 'bia@example.com', 'Bia', 'dev');
            INSERT INTO directories (provider, enabled, issuer) VALUES ('idp-a', true, 'https://login.example.com'), ('idp-off', false, 'https://outro.example.com');
            INSERT INTO login_groups (provider, source, issuer, admin_group, admin_directory_group) VALUES ('idp-a', 'scim', 'https://login.example.com', 'Chefia', 'scg-1');
            INSERT INTO login_group_links (provider, group_name, directory_group, team_id, role) VALUES ('idp-a', 'Chefia', 'scg-1', 'time-robo', 'member');
            INSERT INTO directory_groups (id, provider, name, created_at, updated_at) VALUES ('scg-1', 'idp-a', 'Chefia', {VELHO}, {VELHO});
            INSERT INTO directory_members VALUES ('scg-1', 'scu-bia');
            INSERT INTO team_members (team_id, user_id, role, from_group) VALUES ('time-robo', '{BIA}', 'member', 'idp-a'), ('time-robo', '{ANA}', 'member', '');
            UPDATE users SET role = 'admin', admin_group = CASE id WHEN '{BIA}' THEN 'idp-a' ELSE '' END;
            INSERT INTO directory_tokens (id, provider, token_hash, hint, created_at) VALUES ('sct-1', 'idp-a', 'h', 'abcd', {VELHO});
            INSERT INTO directory_users (id, provider, external_id, user_name, active, account_id, created_at, updated_at) VALUES
              ('scu-bia', 'idp-a', 'bia', 'bia', true, '{BIA}', {VELHO}, {VELHO}), ('scu-espera', 'idp-a', 'caio', 'caio', true, NULL, {VELHO}, {VELHO}),
              ('scu-fora', 'idp-a', 'eva', 'eva', false, NULL, {VELHO}, {VELHO}), ('scu-parado', 'idp-off', 'ana', 'ana', true, '{ANA}', {VELHO}, {VELHO});
            INSERT INTO session_shares (id, sandbox_id, session, owner_id, user_id, level, created_at, expires_at, session_created_at, by_name, changes_team, attachments_team, preview_team, preview_port)
              VALUES ('shr-1', 'ligada', 's', '{ANA}', '{BIA}', 'watch', {VELHO}, now() + interval '1 day', {VELHO}, true, '', '', '', 3000);
            INSERT INTO sandbox_prints (id, sandbox_id, session, url, title, media_type, width, height, image, created_at)
              VALUES ('prt-1', 'ligada', 's', 'http://localhost:3000/', 'Entrar', 'image/png', 1, 1, 'x', {VELHO});
            INSERT INTO session_recordings (id, owner_id, sandbox_id, session, session_created_at, started_at, keep_until, bytes, chunks, key)
              VALUES ('rec-1', '{ANA}', 'ligada', 's', {VELHO}, {VELHO}, now() + interval '1 day', 1, 1, 'x');
            INSERT INTO session_recording_chunks (recording_id, seq, data) VALUES ('rec-1', 0, 'x');
            INSERT INTO print_posts (id, sandbox_id, print_id, ref, url, by_agent, created_at, published_at)
              VALUES ('ppo-1', 'ligada', 'prt-1', '!1', 'https://git.example.com/1', true, {VELHO}, {VELHO});
            UPDATE triggers SET prints = '{{"max": 3}}' WHERE id = 'trg-issue';
            INSERT INTO session_suggestions (id, share_id, session_created_at, text, digest, state, created_at, expires_at)
              VALUES ('sug-1', 'shr-1', {VELHO}, 'Sugestão de Bia: x', 'd', 'pending', {VELHO}, now() + interval '1 day');
            INSERT INTO session_drives (id, sandbox_id, session, share_id, user_id, created_at, expires_at, typed_at, ended_at, reason) VALUES
              ('drv-1', 'ligada', 's', 'shr-1', '{BIA}', {VELHO}, now() + interval '1 hour', {VELHO}, NULL, ''),
              ('drv-0', 'ligada', 's', 'shr-0', '{BIA}', {VELHO}, {VELHO}, NULL, {VELHO}, 'retomado');
            INSERT INTO handoffs (id, sandbox_id, owner_id, user_id, title, branch, commit_id, summary, created_at, expires_at)
              VALUES ('hof-1', 'ligada', '{ANA}', '{BIA}', 'Login', 'login', 'a', 'resumo', {VELHO}, now() + interval '1 day');
            INSERT INTO sandbox_briefs (sandbox_id, from_id, from_name, text, created_at) VALUES ('ligada', '{BIA}', 'Bia', 'resumo', {VELHO});
            INSERT INTO sandbox_prompts (sandbox_id, text) VALUES ('ligada', 'Corrija o login');
            INSERT INTO network_lists (scope, target_id, hosts) VALUES ('blueprint', 'linux', '{{}}');
            INSERT INTO teams (id, name, policy) VALUES ('time-rede', 'Rede', '{{}}');
            INSERT INTO team_members (team_id, user_id, role) VALUES ('time-rede', '{ANA}', 'member');
            INSERT INTO variables (id, owner_id, team_id, repo, name) VALUES
              ('var-1', '{ANA}', NULL, 'git.example.com/acme/api', 'CHAVE'), ('var-2', NULL, 'time-rede', '', 'CHAVE');
            INSERT INTO mcp_servers (id, level, owner_id, team_id, name, description, url, enabled, unattended, ready, saved_by, created_at, updated_at) VALUES
              ('mcp-1', 'organization', NULL, NULL, 'docs', 'Documentação.', 'https://mcp.example.com/v1', true, true, true, '{ANA}', {VELHO}, {VELHO});
            INSERT INTO mcp_logins (id, server_id, user_id, url, issuer) VALUES ('mcl-1', 'mcp-1', '{ANA}', 'https://mcp.example.com/v1', 'https://login.example.com');
            INSERT INTO chat_channels (service, enabled, account, name, updated_at) VALUES ('slack', true, 'T1/U0', 'agentes', {VELHO});
            INSERT INTO chat_links (user_id, service, account, name, channel, created_at) VALUES ('{ANA}', 'slack', 'T1/U1', '', 'D1', {VELHO});
            INSERT INTO chat_messages (service, id, account, channel, thread, received_at) VALUES ('slack', 'Ev1', 'T1/U1', 'D1', '', {VELHO});
            INSERT INTO network_grants (blueprint_id, team_id, host, reason) VALUES ('linux', NULL, 'repo.example.com', 'bibliotecas'), (NULL, 'time-rede', 'registry.example.com', 'imagens');
            INSERT INTO network_requests (id, blueprint_id, host, reason, requested_by, status, expires_at)
              VALUES ('nrq-1', 'linux', 'cdn.example.com', 'bibliotecas', '{ANA}', 'pending', now() + interval '1 day');
            INSERT INTO network_requests (id, team_id, host, reason, requested_by, status, expires_at)
              VALUES ('nrq-2', 'time-rede', 'cdn.example.com', 'imagens', '{ANA}', 'pending', now() + interval '1 day');
            INSERT INTO network_identity (state, checked_at) VALUES ('ok', {VELHO});
            UPDATE sandboxes SET network_limit = '{{}}' WHERE id = 'suspensa';
            INSERT INTO webhook_policy (enabled, hosts) VALUES (true, '{{}}');
            INSERT INTO webhooks (id, owner_id, scope, name, url, host, events, state, created_at)
              VALUES ('whk-1', '{ANA}', 'personal', 'CI', 'https://ci.example.com', 'ci.example.com', '{{task.failed}}', 'active', {VELHO});
            INSERT INTO webhooks (id, owner_id, scope, name, url, host, events, state, created_at, removed) VALUES
              ('whk-siem', '{ANA}', 'organization', 'SIEM', 'https://siem.example.com', 'siem.example.com', '{{audit.recorded}}', 'active', {VELHO}, false),
              ('whk-apagado', '{ANA}', 'organization', 'Antigo', 'https://siem.example.com', 'siem.example.com', '{{audit.recorded}}', 'paused', {VELHO}, true);
            INSERT INTO webhook_deliveries (id, webhook_id, event_id, type, body, owner_id, team_id, sandbox_id, trigger_id, status, next_attempt_at, created_at) VALUES
              ('auditoria', 'whk-siem', 'e4', 'audit.recorded', 'corpo', '{ANA}', '', '', '', 'pending', {VELHO}, {VELHO}),
              ('ultima', 'whk-apagado', 'e4', 'audit.recorded', 'corpo', '{ANA}', '', '', '', 'pending', {VELHO}, {VELHO});
            INSERT INTO webhook_deliveries (id, webhook_id, event_id, type, body, owner_id, team_id, sandbox_id, trigger_id, status, next_attempt_at, last_attempt_at, created_at) VALUES
              ('nova', 'whk-1', 'e1', 'task.failed', 'corpo', '{ANA}', '', '', '', 'pending', {VELHO}, NULL, {VELHO}),
              ('tentada', 'whk-1', 'e2', 'task.failed', 'corpo', '{ANA}', '', '', '', 'pending', {VELHO}, {VELHO}, {VELHO}),
              ('entregue', 'whk-1', 'e3', 'task.failed', 'corpo', '{ANA}', '', '', '', 'delivered', {VELHO}, {VELHO}, {VELHO});
            INSERT INTO data_retention (audit_days, task_days, usage_days, revision) VALUES (180, 30, 100, 4);
            UPDATE image_cleanup SET mode = 'delete', last_run_at = {VELHO}, compact_at = {VELHO}, compact_hour = 3, time_zone = 'UTC';
            INSERT INTO image_leftovers (ref, digest, first_seen, last_seen) VALUES ('remote-agents/blueprint-linux:1', 'sha256:a', {VELHO}, {VELHO})""")

    def test_nada_que_o_control_plane_apagaria_ou_reaproveitaria(self):
        self.restaurar(self.criar())
        self.assertEqual(sql("destino", "SELECT id, state, detail <> '' FROM tasks ORDER BY id"), ["abrindo|failed|t", "agendada|running|f", "na-fila|waiting|f", "na-fila-antes|waiting|f", "pronta|done|f"])
        # Quem esperava continua na ordem, com o prazo novo, e só começa se alguém confirmar.
        self.assertEqual(sql("destino", "SELECT id, restored, pending, waiting_since > now() - interval '1 hour' FROM tasks WHERE state = 'waiting' ORDER BY waiting_since"),
                         ["na-fila-antes|t|faça|t", "na-fila|t|faça|t"])
        self.assertEqual(sql("destino", "SELECT count(*) FROM tasks WHERE state <> 'waiting' AND (restored OR pending <> '' OR waiting_since IS NOT NULL)"), ["0"])
        # Em suspending, ele confere se está ligada; em deleting, apagaria. Sem a
        # referência, retomar copiaria o blueprint por cima do workspace.
        self.assertEqual(sql("destino", "SELECT id, state, provider_ref FROM sandboxes WHERE id <> 'sbx1' ORDER BY id"), [
            "apagando|suspending|c3", "criando|suspending|ra-criando", "falhou|failed|ra-falhou",
            "ligada|suspending|c2", "reserva|suspending|c4", "suspensa|suspending|c1"])
        self.assertEqual(sql("destino", "SELECT count(*) FROM sandboxes WHERE pool <> '' OR updated_at < now() - interval '1 hour'"), ["0"])
        # As variáveis da pessoa ficam fora das tarefas até ela escolher de novo. A sandbox que ela abriu não muda.
        self.assertEqual(sql("destino", "SELECT DISTINCT own_variables->>'mode' FROM triggers"), ["none"])
        self.assertEqual(sql("destino", "SELECT id, own_variables->>'mode' FROM sandboxes WHERE own_variables IS NOT NULL OR freed_variables <> '{}' ORDER BY id"),
                         ["ligada|none", "reserva|none"])
        # O aviso e o "tudo enviado" são de antes da cópia: o dono é avisado de novo.
        self.assertEqual(sql("destino", "SELECT work, agreed_keep, keep_on_since IS NULL, delete_at IS NULL, notice_at IS NULL, notice_sent, suspended_at > now() - interval '1 hour', pinned FROM sandboxes WHERE id = 'suspensa'"),
                         ["unknown|0|t|t|t|f|t|t"])
        # A revisão em curso não continua, e o resumo já publicado será atualizado. O revisor é ligado de novo por alguém.
        self.assertEqual(sql("destino", "SELECT id, state, sandbox_id, deadline IS NULL, data->>'note', data ?| array['next', 'retryAt', 'noBudget'], data ? 'change', data->>'detail' <> '' FROM reviews ORDER BY id"),
                         ["rev-1|failed||t|9|f|f|t", "rev-2|done||t|8|f|f|"])
        self.assertEqual([sql(b, "SELECT count(*) FROM triggers WHERE review IS NOT NULL") for b in ("origem", "destino")], [["1"], ["0"]])
        # A correção do CI não recomeça, e as tentativas gastas continuam contadas.
        self.assertEqual(sql("destino", "SELECT id, state, attempts, check_at IS NULL, data ? 'undo', data->>'url' <> '', data->>'detail' LIKE '%restaurada%' FROM change_fixes ORDER BY id"),
                         ["fix-1|stopped|1|t|f|t|t", "fix-2|done|2|t|f||f"])
        self.assertEqual([sql(b, "SELECT count(*) FROM triggers WHERE fix IS NOT NULL") for b in ("origem", "destino")], [["1"], ["0"]])
        # A tarefa dividida espera a pessoa, e as partes não levam as variáveis dela.
        self.assertEqual(sql("destino", "SELECT id, state, open, held, version, data->'variables'->>'mode', data->'parts'->0->>'state' FROM splits ORDER BY id"),
                         ["spl-1|running|t|t|4|none|running", "spl-2|proposed|f|f|2|none|", "spl-3|canceled|f|f|5|none|"])
        self.assertEqual(sql("destino", "SELECT count(*) FROM repo_bases"), ["0"])
        # A renovação guardada na cópia já foi gasta: a conta fica, e pede outra autorização.
        # A de um App instalado também espera alguém confirmar: a cópia não age por ela.
        self.assertEqual(sql("destino", "SELECT id, reconnect FROM git_connections ORDER BY id"), ["con-app|restored", "con-oauth|restored", "con-parada|restored", "con-token|"])
        self.assertEqual(sql("destino", "SELECT client_id FROM code_apps"), ["id"])
        # Um token de API revogado depois da cópia não volta a valer.
        self.assertEqual(sql("destino", "SELECT count(*) FROM api_tokens"), ["0"])
        # Nem um login no navegador que alguém encerrou.
        self.assertEqual([sql(b, "SELECT count(*) FROM web_sessions") for b in ("origem", "destino")], [["1"], ["0"]])
        # O segundo fator volta, com o último código usado: restaurar não o contorna. Os códigos de
        # recuperação, que podem ter sido usados depois, e o que estava pela metade, não.
        self.assertEqual(sql("destino", "SELECT id, last_step, (SELECT count(*) FROM recovery_codes), (SELECT count(*) FROM login_steps) FROM second_factors"), ["fac-1|59000000|0|0"])
        # Nem os grupos do login: a ligação fica para conferir, mas ninguém entra num time nem vira administrador por ela.
        self.assertEqual(sql("destino", "SELECT claim, admin_group, problem, problem_at IS NULL, (SELECT count(*) FROM login_group_links) FROM login_groups"), ["|||t|2", "|||t|2"])
        # Nem o time e o papel que um grupo do SCIM deu: a pessoa pode ter saído dele depois. Quem foi incluído à mão continua.
        self.assertEqual([sql(b, "SELECT u.name, m.from_group FROM team_members m JOIN users u ON u.id = m.user_id WHERE m.team_id = 'time-robo' ORDER BY 1") for b in ("origem", "destino")], [["Ana|", "Bia|idp-a"], ["Ana|"]])
        self.assertEqual(sql("destino", "SELECT source, admin_directory_group, (SELECT count(*) FROM directory_groups) + (SELECT count(*) FROM directory_members) FROM login_groups WHERE provider = 'idp-a'"), ["login||0"])
        self.assertEqual(sql("destino", "SELECT count(*) FROM login_group_links WHERE directory_group <> ''"), ["0"])
        self.assertEqual(sql("destino", "SELECT name, role, admin_group FROM users ORDER BY name"), ["Ana|admin|", "Bia|dev|"])
        # Nem o token do SCIM, nem quem o provedor pode ter desligado depois da cópia: todas esperam ele as mandar de novo.
        self.assertEqual([sql(b, "SELECT count(*) FROM directory_tokens") for b in ("origem", "destino")], [["1"], ["0"]])
        self.assertEqual(sql("destino", "SELECT id, active, restored FROM directory_users ORDER BY id"), ["scu-bia|f|t", "scu-espera|f|t", "scu-fora|f|f", "scu-parado|t|f"])
        self.assertEqual([sql(b, "SELECT name, disabled, blocked_by_admin, blocked_by_provider FROM users ORDER BY name") for b in ("origem", "destino")],
                         [["Ana|f|f|f", "Bia|f|f|f"], ["Ana|f|f|f", "Bia|t|f|t"]])
        self.assertEqual(sql("destino", "SELECT provider, problem <> '', problem_at IS NOT NULL FROM directories ORDER BY provider"), ["idp-a|t|t", "idp-off|f|f"])
        # Nem o convite para uma sessão, que existia na origem, e com ele as mudanças e os anexos.
        self.assertEqual([sql(b, "SELECT count(*) FROM session_shares") for b in ("origem", "destino")], [["1"], ["0"]])
        # Nem o controle dela; que ela digitou na sandbox, o banco continua dizendo.
        self.assertEqual(sql("destino", "SELECT id, ended_at > now() - interval '1 hour', reason, typed_at IS NOT NULL FROM session_drives ORDER BY id"),
                         ["drv-0|f|retomado|f", "drv-1|t|restaurada de um backup|t"])
        # Nem o que a pessoa convidada sugeriu.
        self.assertEqual([sql(b, "SELECT count(*) FROM session_suggestions") for b in ("origem", "destino")], [["1"], ["0"]])
        # Nem um print do navegador, vencido ou que o dono apagou: ele nem entra no pacote.
        self.assertEqual([sql(b, "SELECT count(*) FROM sandbox_prints") for b in ("origem", "destino")], [["1"], ["0"]])
        self.assertEqual([sql(b, "SELECT count(*) FROM print_posts") for b in ("origem", "destino")], [["1"], ["0"]])
        # Nem uma gravação de sessão, vencida ou que a pessoa apagou.
        self.assertEqual([sql(b, "SELECT (SELECT count(*) FROM session_recordings) || '|' || (SELECT count(*) FROM session_recording_chunks)") for b in ("origem", "destino")], [["1|1"], ["0|0"]])
        # E o agente só volta a publicar prints sozinho se alguém ligar isso de novo.
        self.assertEqual([sql(b, "SELECT count(*) FROM triggers WHERE prints IS NOT NULL") for b in ("origem", "destino")], [["1"], ["0"]])
        # Nem o trabalho que esperava resposta; o resumo do que já foi aceito fica.
        self.assertEqual([sql(b, "SELECT count(*) FROM handoffs") for b in ("origem", "destino")], [["1"], ["0"]])
        self.assertEqual(sql("destino", "SELECT sandbox_id, text FROM sandbox_briefs"), ["ligada|resumo"])
        # Nem o pedido que esperava a primeira sessão, que ela pode já ter feito.
        self.assertEqual([sql(b, "SELECT count(*) FROM sandbox_prompts") for b in ("origem", "destino")], [["1"], ["0"]])
        # Nem um destino liberado a um blueprint ou a um time, que pode ter sido encerrado; o que restringe fica.
        for tabela, havia in (("network_grants", "2"), ("network_requests", "2"), ("network_identity", "1")):
            self.assertEqual([sql(b, f"SELECT count(*) FROM {tabela}") for b in ("origem", "destino")], [[havia], ["0"]], tabela)
        self.assertEqual(sql("destino", "SELECT target_id, hosts FROM network_lists"), ["linux|{}"])
        self.assertEqual(sql("destino", "SELECT network_limit FROM sandboxes WHERE id = 'suspensa'"), ["{}"])
        # Nenhum evento velho sai de novo; os webhooks continuam ligados.
        self.assertEqual(sql("destino", "SELECT id, status, body FROM webhook_deliveries ORDER BY id"), ["auditoria|discarded|", "entregue|delivered|corpo", "nova|discarded|", "tentada|discarded|corpo"])
        self.assertEqual(sql("destino", "SELECT w.id, p.enabled, w.state FROM webhook_policy p, webhooks w ORDER BY w.id"), ["whk-1|t|active", "whk-siem|t|active"])
        # A auditoria que esperava vira um período que falta no destino, à vista de quem administra.
        self.assertEqual(sql("destino", "SELECT audit_gap_since < now() - interval '29 days', audit_gap_until > now() - interval '1 day' FROM webhooks WHERE id = 'whk-siem'"), ["t|t"])
        # Um prazo antigo não apaga registros logo depois da restauração.
        self.assertEqual(sql("destino", "SELECT audit_days, task_days, usage_days, revision FROM data_retention"), ["0|0|0|5"])
        # Nem uma variável de time ou de um repositório: o segredo pode ter sido apagado ou trocado.
        self.assertEqual([sql(b, "SELECT count(*) FROM variables") for b in ("origem", "destino")], [["2"], ["0"]])
        # Nem um servidor MCP: volta desligado, e quem cuida dele informa a credencial de novo.
        self.assertEqual([sql(b, "SELECT enabled, unattended, ready FROM mcp_servers") for b in ("origem", "destino")], [["t|t|t"], ["f|f|f"]])
        # Nem a conexão de uma pessoa a ele, que ela pode ter desfeito.
        self.assertEqual([sql(b, "SELECT count(*) FROM mcp_logins") for b in ("origem", "destino")], [["1"], ["0"]])
        # Nem um canal de chat, nem as contas ligadas a ele.
        chat = "SELECT (SELECT count(*) FROM chat_channels), (SELECT count(*) FROM chat_links), (SELECT count(*) FROM chat_messages)"
        self.assertEqual([sql(b, chat) for b in ("origem", "destino")], [["1|1|1"], ["0|0|0"]])
        # A limpeza não apaga imagens com base num banco que não conhece as mais novas.
        self.assertEqual(sql("destino", "SELECT mode, last_run_at IS NULL, compact_at IS NULL, compact_hour FROM image_cleanup"), ["off|t|t|3"])
        self.assertEqual([sql(b, "SELECT count(*) FROM image_leftovers") for b in ("origem", "destino")], [["1"], ["0"]])
        # A versão em teste perdeu a sandbox e a rodada: a anterior continua valendo.
        self.assertEqual(sql("destino", "SELECT version, status FROM blueprint_versions ORDER BY version"), ["1|ready", "2|rejected"])
        self.assertEqual([sql(b, "SELECT count(*) FROM workspace_leftovers") for b in ("origem", "destino")], [["1"], ["0"]])
        self.assertEqual(sql("destino", "SELECT id FROM blueprint_runs"), ["run-0"])
        self.assertEqual(sql("destino", "SELECT test, refresh, on_fix, next_run_at IS NULL, workspace FROM blueprint_upkeep"), ["t|t|t|t|f"])
        # Sem a opção, a automação continua como estava.
        self.assertEqual(sql("destino", "SELECT id, warm, next_run_at IS NULL FROM triggers ORDER BY id"), ["trg-agenda|0|f", "trg-issue|1|t"])

    def test_a_restauracao_nao_tira_o_ultimo_administrador_que_entra(self):
        """Com o login por senha desligado, a conta própria não entra: só conta com ele ligado."""
        for ligado, papel in (("false", "admin|idp-a"), ("true", "dev|")):
            with self.subTest(senha=ligado):
                sql("origem", f"UPDATE users SET subject = 'local|ana' WHERE id = '{ANA}'; UPDATE login_settings SET local_enabled = {ligado}")
                self.addCleanup(sql, "origem", f"UPDATE users SET subject = 'ana' WHERE id = '{ANA}'; UPDATE login_settings SET local_enabled = false")
                arquivo = self.criar()
                self.restaurar(arquivo, "--substituir")
                arquivo.unlink()
                self.assertEqual(sql("destino", f"SELECT role, admin_group FROM users WHERE id = '{BIA}'"), [papel])

    def test_sem_automacao(self):
        self.assertIn("agendamentos pausados", self.restaurar(self.criar(), "--sem-automacao"))
        self.assertEqual(sql("destino", "SELECT test, refresh, on_fix, workspace FROM blueprint_upkeep"), ["t|f|f|f"])
        self.assertEqual(sql("destino", "SELECT count(*) FROM triggers WHERE warm > 0 OR next_run_at IS NOT NULL OR secret_hash <> ''"), ["0"])
        self.assertEqual(sql("destino", "SELECT enabled FROM webhook_policy"), ["f"])
        self.assertEqual(sql("destino", "SELECT audit_gap_since IS NOT NULL, audit_gap_until IS NULL FROM webhooks WHERE id = 'whk-siem'"), ["t|t"])
        # O webhook antigo não acha mais o gatilho, e o histórico continua ligado a ele.
        self.assertEqual(sql("destino", "SELECT count(*) FROM triggers WHERE id = 'trg-issue'"), ["0"])
        self.assertEqual(sql("destino", "SELECT k.id, t.provider FROM tasks k JOIN triggers t ON t.id = k.trigger_id ORDER BY k.id"),
                         ["abrindo|github", "agendada|schedule", "na-fila|github", "na-fila-antes|github", "pronta|github"])
        self.assertEqual(sql("destino", "SELECT id, state, open, held, data->'parts'->0->>'state', data->'parts'->1->>'state', data->'join'->>'state' FROM splits ORDER BY id"),
                         ["spl-1|canceled|f|f|canceled|done|canceled", "spl-2|canceled|f|f|||", "spl-3|canceled|f|f|||"])
        # A cópia para testes não trabalha no repositório de verdade.
        self.assertEqual(sql("destino", "SELECT count(*) FROM tasks WHERE state = 'waiting' OR restored OR pending <> ''"), ["0"])

    def test_os_ajustes_valem_para_toda_versao_do_banco(self):
        for i, migracao in enumerate(sorted((pathlib.Path(backup.__file__).parent / "migrations").glob("*.sql"))):
            with self.subTest(migracao.stem):
                sql("destino", migracao.read_text())
                if i == 0:
                    sql("destino", f"INSERT INTO users (id, subject, email, name, role) VALUES ('{ANA}', 'ana', 'a@example.com', 'Ana', 'dev')")
                sql("destino", f"INSERT INTO sandboxes (id, owner_id, blueprint, state) VALUES ('s{i}', '{ANA}', 'linux', 'deleting')")
                if i > 0:
                    sql("destino", f"""INSERT INTO triggers (id, owner_id, repo_url, label, blueprint, permission_mode, secret_hash) VALUES ('t{i}', '{ANA}', '', '', '', '', 'h');
                        INSERT INTO tasks (id, trigger_id, owner_id, project, issue_iid, branch, state) VALUES ('k{i}', 't{i}', '{ANA}', 'p{i}', 1, '', 'starting')""")
                sql("destino", ajustes.sql(sem_automacao=True))
                self.assertEqual(sql("destino", "SELECT count(*) FROM sandboxes WHERE state = 'deleting'"), ["0"])
                if i > 0:
                    self.assertEqual(sql("destino", "SELECT count(*) FROM tasks JOIN triggers t ON t.id = trigger_id WHERE state = 'starting' OR t.id = 't%d'" % i), ["0"])

    def test_avisa_se_a_agent_key_e_outra(self):
        arquivo = self.criar()
        self.assertIn("não é a da cópia", self.restaurar(arquivo, agente="outra"))
        self.assertNotIn("não é a da cópia", self.restaurar(arquivo, "--substituir"))
        self.assertNotIn("não é a da cópia", self.restaurar(arquivo, "--substituir", agente=""))

    def test_avisa_do_cofre_em_uso_com_banco_novo(self):
        arquivo = self.criar()
        self.destino.dados = {"users/velho/env": {"A": "1"}}
        self.assertIn("o cofre já está em uso", self.restaurar(arquivo, "--substituir"))
        self.assertNotIn("o cofre já está em uso", self.restaurar(arquivo, "--substituir"))


class Recusas(Caso):
    """Em todas, o destino fica como estava e nada em claro sobra."""

    def tearDown(self):
        self.assert_nada_em_claro()

    def test_pacote_corrompido_ou_cortado(self):
        arquivo = self.criar()
        inteiro = arquivo.read_bytes()
        meio = len(inteiro) // 2
        trocado = inteiro[:meio] + bytes([inteiro[meio] ^ 1]) + inteiro[meio + 1:]
        for dados in (trocado, inteiro[:meio], inteiro[:-20], b"", b"nada disso"):
            with self.subTest(tamanho=len(dados)):
                arquivo.write_bytes(dados)
                self.assertIn("não abriu o pacote", self.restaurar(arquivo, codigo=1))
                self.rodar("verificar", arquivo, "--identidade", BASE / "chave", codigo=1)
                self.assert_vazio()

    def test_chave_errada_ou_ausente(self):
        arquivo = self.criar()
        self.assertIn("não é a deste pacote", self.restaurar(arquivo, chave="outra", codigo=1))
        self.assertIn("chave privada", self.restaurar(arquivo, chave="nenhuma", codigo=1))
        self.assertIn("não consigo ler", self.restaurar(self.pasta / "nenhum", codigo=1))
        self.assert_vazio()

    def test_destino_que_nao_esta_vazio(self):
        arquivo = self.criar()
        with self.subTest("banco"):
            sql("destino", "CREATE TABLE minha (id int)")
            self.assertIn("banco de destino não está vazio", self.restaurar(arquivo, codigo=1))
            self.assertEqual(banco.Banco(url("destino")).objetos(), 1)
            self.assertEqual(self.destino.dados, {})
            sql("destino", "DROP TABLE minha")
        with self.subTest("cofre"):
            self.destino.dados = {"users/bia/env": {"A": "1"}}
            self.assertIn("cofre de destino já tem segredos", self.restaurar(arquivo, codigo=1))
            self.assertEqual(self.destino.dados, {"users/bia/env": {"A": "1"}})
            self.assertEqual(banco.Banco(url("destino")).objetos(), 0)

    def test_control_plane_ainda_ligado(self):
        arquivo = self.criar()
        sql("postgres", "CREATE ROLE plataforma LOGIN")
        self.addCleanup(sql, "postgres", "DROP ROLE plataforma")
        outro = subprocess.Popen(["psql", "-XqAt", "-h", BASE, "-U", "ra", "destino"], text=True, stdin=subprocess.PIPE, stdout=subprocess.PIPE)
        self.addCleanup(outro.communicate)
        outro.stdin.write("SELECT 1;\n")
        outro.stdin.flush()
        outro.stdout.readline()
        saida = self.restaurar(arquivo, "--substituir", codigo=1)
        self.assertIn("pare o control plane", saida)
        self.assertIn("usuários: ra)", saida)
        # Quem restaura pode ser outro usuário, que não vê os detalhes da conexão.
        self.assertEqual(comando("psql", "-XqAt", "-h", BASE, "-U", "plataforma", "destino", input=banco.CONEXOES).split(), ["ra"])
        self.assert_vazio()

    def test_pacote_de_antes_da_escolha_das_variaveis(self):
        """O banco como era na 0072: a migração que falta não pode dar todas a quem voltou."""
        sql("postgres", "CREATE DATABASE antigo")
        self.addCleanup(sql, "postgres", "DROP DATABASE antigo")
        migracoes = sorted((pathlib.Path(backup.__file__).parent / "migrations").glob("*.sql"))
        corte = next(i for i, m in enumerate(migracoes) if m.name.startswith("0073_"))
        for migracao in migracoes[:corte]:
            sql("antigo", migracao.read_text())
        sql("antigo", "CREATE TABLE schema_migrations (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now());"
            + "".join(f"INSERT INTO schema_migrations (name) VALUES ('migrations/{m.name}');" for m in migracoes[:corte]))
        sql("antigo", f"""
            INSERT INTO users (id, subject, email, name, role) VALUES ('{ANA}', 'ana', 'ana@example.com', 'Ana', 'dev');
            INSERT INTO triggers (id, owner_id, repo_url, label, blueprint, permission_mode, secret_hash) VALUES ('trg', '{ANA}', 'https://git.example.com/acme/api', 'agent', 'linux', 'plan', 'h');
            INSERT INTO sandboxes (id, owner_id, blueprint, state, pool, origin_task) VALUES
              ('ligada', '{ANA}', 'linux', 'running', '', 'tsk-2'), ('pessoal', '{ANA}', 'linux', 'running', '', ''),
              ('reserva', '{ANA}', 'linux', 'running', 'trg', ''), ('tarefa', '{ANA}', 'linux', 'running', '', '');
            INSERT INTO tasks (id, trigger_id, owner_id, project, issue_iid, branch, state, sandbox_id) VALUES ('tsk-1', 'trg', '{ANA}', 'acme/api', 1, 'a', 'running', 'tarefa');""")
        self.restaurar(self.criar("antigo"))
        for migracao in migracoes[corte:]:  # o que o control plane faz ao iniciar
            sql("destino", migracao.read_text())
        self.assertEqual(sql("destino", "SELECT own_variables->>'mode' FROM triggers"), ["none"])
        self.assertEqual(sql("destino", "SELECT id, coalesce(own_variables->>'mode', 'todas') FROM sandboxes ORDER BY id"),
                         ["ligada|none", "pessoal|todas", "reserva|none", "tarefa|none"])

    def test_pacote_de_versao_mais_nova(self):
        sql("origem", "INSERT INTO schema_migrations (name) VALUES ('migrations/9999_futura.sql')")
        self.addCleanup(sql, "origem", "DELETE FROM schema_migrations WHERE name = 'migrations/9999_futura.sql'")
        arquivo = self.criar()  # copiar é sempre possível; avisa
        self.assertIn("versão mais nova", self.restaurar(arquivo, codigo=1))
        self.assertIn("versão mais nova", self.rodar("verificar", arquivo, "--identidade", BASE / "chave", codigo=1))
        self.assert_vazio()

    def test_cofre_cai_no_meio_do_backup(self):
        self.origem.falhar("GET", depois_de=1)
        self.assertIn("respondeu 503", self.rodar("criar", "--pasta", self.pasta, nome="origem", servidor=self.origem, codigo=1))
        self.assertEqual(list(self.pasta.iterdir()), [])

    def test_cofre_cai_no_meio_da_restauracao(self):
        arquivo = self.criar()
        self.destino.falhar("POST", depois_de=2, vezes=2)
        self.assertIn("desfazendo", self.restaurar(arquivo, codigo=1))
        self.assert_vazio()

    def test_cofre_cai_no_meio_e_o_destino_tinha_dados(self):
        arquivo = self.criar()
        sql("destino", "CREATE TABLE antiga (id int)")
        antes = {"users/velho/env": {"A": "1"}, "users/ana/env": {"REGIAO": "outra"}}
        self.destino.dados = dict(antes)
        self.destino.falhar("POST", depois_de=2, vezes=2)
        self.restaurar(arquivo, "--substituir", codigo=1)
        self.assertEqual(self.destino.dados, antes)
        self.assertEqual(sql("destino", "SELECT count(*) FROM antiga"), ["0"])

    def test_cofre_cai_ao_apagar_as_sobras(self):
        arquivo = self.criar()
        self.destino.dados = {"users/velho/env": {"A": "1"}}
        self.destino.falhar("DELETE", depois_de=0)
        saida = self.restaurar(arquivo, "--substituir", codigo=1)
        self.assertIn("já valem", saida)
        self.assertIn("rode o mesmo comando de novo", saida)
        self.assertEqual(retrato("destino"), retrato("origem"))
        self.assertEqual(self.destino.dados, {**SEGREDOS, "users/velho/env": {"A": "1"}})
        self.destino.antes = lambda *_: None
        self.restaurar(arquivo, "--substituir")
        self.assertEqual(self.destino.dados, SEGREDOS)

    def test_banco_cai_antes_de_confirmar_e_rodar_de_novo_resolve(self):
        arquivo = self.criar()

        def derrubar(metodo, _caminho):
            if metodo == "POST":
                sql("postgres", "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = 'destino'")

        self.destino.antes = derrubar
        self.assertIn("rode de novo", self.restaurar(arquivo, codigo=1))
        self.assertEqual(banco.Banco(url("destino")).objetos(), 0)
        self.destino.antes = lambda *_: None
        self.restaurar(arquivo)
        self.assertEqual(retrato("destino"), retrato("origem"))

    def test_interrompido_no_meio(self):
        arquivo = self.criar()
        casos = [(["criar", "--pasta", self.pasta], "origem", self.origem, "GET"),
                 (["restaurar", arquivo, "--identidade", BASE / "chave"], "destino", self.destino, "POST")]
        for args, nome, servidor, metodo in casos:
            for sinal in (signal.SIGINT, signal.SIGTERM):
                with self.subTest(args[0], sinal=sinal):
                    chegou, solta = threading.Event(), threading.Event()
                    conta = []

                    def antes(recebido, _caminho):
                        conta.append(recebido)
                        if conta.count(metodo) == 2 and not chegou.is_set():
                            chegou.set()
                            solta.wait(30)

                    servidor.antes = antes
                    processo = self.abrir(args, nome, servidor)
                    self.assertTrue(chegou.wait(60))
                    processo.send_signal(sinal)
                    saida, _ = processo.communicate(timeout=60)
                    solta.set()
                    servidor.antes = lambda *_: None
                    self.assertEqual(processo.returncode, 130, saida)
                    self.assertEqual([f.name for f in self.pasta.iterdir()], [arquivo.name])
                    self.assertEqual(banco.Banco(url("destino")).objetos(), 0)

    def test_erros_de_configuracao(self):
        errada = url("origem").replace(SENHA, "x")
        for nome, valor, mensagem in (("BACKUP_RECIPIENT", "", "falta a chave pública"), ("BACKUP_RECIPIENT", "age1errada", "não cifrou"),
                                      ("OPENBAO_TOKEN", "", "OPENBAO_TOKEN"), ("OPENBAO_TOKEN", "outro", "política"),
                                      ("CP_OPENBAO_URL", "http://127.0.0.1:1", "fora do ar"), ("CP_DATABASE_URL", errada, "o banco recusou"),
                                      ("CP_DATABASE_URL", url("destino"), "não aponta para um banco da plataforma")):
            env = {**os.environ, "CP_DATABASE_URL": url("origem"), "CP_OPENBAO_URL": self.origem.url, "OPENBAO_TOKEN": TOKEN,
                   "BACKUP_RECIPIENT": CHAVES[0], nome: valor}
            with self.subTest(nome, valor=valor):
                r = subprocess.run([sys.executable, backup.__file__, "criar", "--pasta", self.pasta], env=env, capture_output=True, text=True, timeout=60)
                self.assertEqual(r.returncode, 1, r.stderr)
                self.assertIn(mensagem, r.stderr)
                self.assertNotIn(SENHA, r.stderr)
                self.assertEqual(list(self.pasta.iterdir()), [])


class Desfazer(unittest.TestCase):
    def test_cofre_que_nao_volta(self):
        servidor = CofreSimulado({"a": {"x": "1"}})
        self.addCleanup(servidor.server_close)
        self.addCleanup(servidor.shutdown)
        alvo = cofre.Cofre(servidor.url, TOKEN)
        gravacao = cofre.Gravacao(alvo, {"a": {"x": "1"}, "b": {"x": "2"}, "c": {"x": "3"}}, alvo.tudo())
        servidor.falhar("POST", depois_de=1)
        with self.assertRaises(Falha):
            gravacao.gravar()
        # "a" já era igual: não foi tocado, e não pode ser apagado.
        self.assertEqual(gravacao.desfazer(tentativas=2, pausa=0), ["b", "c"])
        servidor.antes = lambda *_: None
        self.assertEqual(gravacao.desfazer(), [])
        self.assertEqual(servidor.dados, {"a": {"x": "1"}})


class Pacote(unittest.TestCase):
    """O age prova que o pacote está inteiro, e não quem o fez."""

    def montar(self, mexer):
        arquivo = tempfile.TemporaryFile()
        self.addCleanup(arquivo.close)
        with pacote.Escrita(arquivo, [CHAVES[0]]) as escrita:
            mexer(escrita)
        return arquivo

    def recusar(self, arquivo, mensagem):
        with self.assertRaisesRegex(Falha, mensagem):
            pacote.ler(arquivo, str(BASE / "chave"))

    def test_conteudo_que_nao_confere(self):
        def com(*passos):
            def mexer(escrita):
                for passo in passos:
                    passo(escrita)
            return self.montar(mexer)

        def dump(e): e._juntar("banco/000001", b"dump")
        def segredos(e): e.cofre({})
        def fim(e): e.terminar({"migracoes": ["m"]})
        def soma_errada(e): e.somas["cofre.json"]["sha256"] = "0"

        manifesto, lidos = pacote.ler(com(dump, segredos, fim), str(BASE / "chave"))
        self.assertEqual((manifesto["migracoes"], lidos), (["m"], {}))
        self.recusar(com(dump, segredos, soma_errada, fim), "somas")
        for texto in (b"[]", b"1", b"null", b"{"):
            self.recusar(com(dump, segredos, lambda e: e._juntar("manifesto.json", texto), lambda e: (e.tar.close(), e.age.stdin.close(), e.age.wait())), "inválido|incompleto")
        self.recusar(com(dump, lambda e: e.cofre([]), fim), "inválido")
        self.recusar(com(segredos, fim), "incompleto")
        self.recusar(com(dump, fim), "incompleto")
        self.recusar(com(dump, segredos, lambda e: e._juntar("../fora", b""), fim), "inesperada")
        self.recusar(com(dump, lambda e: e._juntar("banco/000003", b""), segredos, fim), "inesperada")

    def test_manifesto_com_tipos_errados(self):
        for manifesto in ({}, {"migracoes": "m"}, {"migracoes": [1]}, {"migracoes": backup.migracoes_do_codigo(), "guardar_a_parte": []}):
            def mexer(e):
                e._juntar("banco/000001", b"dump")
                e.cofre({})
                e.terminar(manifesto)

            with self.subTest(manifesto), self.assertRaises(Falha):
                backup.conferir(self.montar(mexer), str(BASE / "chave"))

    def test_formato_mais_novo(self):
        atual, pacote.FORMATO = pacote.FORMATO, 2
        try:
            arquivo = self.montar(lambda e: e.terminar({}))
        finally:
            pacote.FORMATO = atual
        self.recusar(arquivo, "só lê o 1")


class Endereco(unittest.TestCase):
    def test_url_do_banco(self):
        for texto, esperado in {
            "postgres://ra:a%40b%2Fc@db.example.com:6432/remote_agents?sslmode=verify-full&sslrootcert=/ca.crt&pool_max_conns=4":
                {"PGHOST": "db.example.com", "PGPORT": "6432", "PGUSER": "ra", "PGPASSWORD": "a@b/c", "PGDATABASE": "remote_agents",
                 "PGSSLMODE": "verify-full", "PGSSLROOTCERT": "/ca.crt"},
            "postgresql://ra@a.example.com,b.example.com:5433/x?target_session_attrs=read-write":
                {"PGHOST": "a.example.com,b.example.com", "PGPORT": "5432,5433", "PGTARGETSESSIONATTRS": "read-write"},
            "postgres://ra:s@[fd00::1]:5432/x": {"PGHOST": "fd00::1", "PGPORT": "5432"},
        }.items():
            env = banco.ambiente(texto)
            self.assertEqual({k: env.get(k) for k in esperado}, esperado)
        with self.assertRaisesRegex(Falha, "formato"):
            banco.ambiente("host=db user=ra password=segredo")


if __name__ == "__main__":
    unittest.main()
