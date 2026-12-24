"""O Postgres da plataforma, pelo pg_dump, pg_restore e psql."""
import contextlib
import os
import re
import subprocess
import time
import urllib.parse

import ajustes
from erros import Falha, encerrar

# Parâmetros da URL que o libpq aceita por variável de ambiente.
OPCOES = {
    "host": "PGHOST", "port": "PGPORT", "user": "PGUSER", "password": "PGPASSWORD", "dbname": "PGDATABASE",
    "sslmode": "PGSSLMODE", "sslrootcert": "PGSSLROOTCERT", "sslcert": "PGSSLCERT", "sslkey": "PGSSLKEY",
    "sslnegotiation": "PGSSLNEGOTIATION", "channel_binding": "PGCHANNELBINDING", "options": "PGOPTIONS",
    "target_session_attrs": "PGTARGETSESSIONATTRS", "connect_timeout": "PGCONNECT_TIMEOUT",
}
# Uma extensão pode criar tabelas e funções num banco ainda sem uso.
OBJETOS = """
SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname !~ '^pg_' AND n.nspname <> 'information_schema'
AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.deptype = 'e')"""
# O tipo das conexões de outros usuários só aparece a quem pode vê-lo.
CONEXOES = """
SELECT usename FROM pg_stat_activity WHERE datname = current_database() AND usename IS NOT NULL
AND coalesce(backend_type, 'client backend') = 'client backend' AND pid <> pg_backend_pid()"""
# O esquema fica: recriá-lo mudaria o dono e as permissões dele.
ESVAZIAR = """SET LOCAL client_min_messages = warning;
DO $$ DECLARE comando text; BEGIN
  FOR comando IN
    SELECT format('DROP %s IF EXISTS %I.%I CASCADE', CASE c.relkind WHEN 'S' THEN 'SEQUENCE' ELSE 'TABLE' END, n.nspname, c.relname)
    FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE n.nspname = 'public' AND c.relkind IN ('r', 'p', 'S')
    AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.deptype = 'e')
    ORDER BY c.relkind = 'S'
  LOOP EXECUTE comando; END LOOP;
END $$;"""
MARCA = "--fim-do-pacote--"


def ambiente(url):
    """Traduz a URL nas variáveis do libpq: na linha de comando, a senha apareceria a todos."""
    partes = urllib.parse.urlsplit(url)
    if partes.scheme not in ("postgres", "postgresql"):
        raise Falha("CP_DATABASE_URL precisa ter o formato postgres://usuário:senha@servidor:porta/banco")
    credencial, _, servidores = partes.netloc.rpartition("@")
    usuario, _, senha = credencial.partition(":")
    # Pode haver mais de um servidor, e o endereço IPv6 vem entre colchetes.
    pares = [re.fullmatch(r"(\[[^]]*\]|[^:]*)(?::(\d*))?", s) for s in servidores.split(",")]
    if not all(pares):
        raise Falha("CP_DATABASE_URL tem um servidor ou uma porta inválidos")
    valores = {
        "PGHOST": ",".join(urllib.parse.unquote(p[1].strip("[]")) for p in pares),
        "PGPORT": ",".join(p[2] or "5432" for p in pares),
        "PGUSER": urllib.parse.unquote(usuario),
        "PGPASSWORD": urllib.parse.unquote(senha),
        "PGDATABASE": urllib.parse.unquote(partes.path.lstrip("/")),
    }
    # As que sobram são do pool do control plane (pool_max_conns), que aqui não existe.
    for nome, valor in urllib.parse.parse_qsl(partes.query):
        if nome in OPCOES:
            valores[OPCOES[nome]] = valor
    limpo = {k: v for k, v in os.environ.items() if not k.startswith("PG") and k not in ("CP_DATABASE_URL", "OPENBAO_TOKEN", "AGENT_KEY")}
    return {**limpo, "PGCONNECT_TIMEOUT": "15", "PGAPPNAME": "remote-agents-backup", **{k: v for k, v in valores.items() if v}}


class Banco:
    def __init__(self, url):
        self.env = ambiente(url)

    def _psql(self, *args):
        # Sem CONTEXT nem DETAIL: neles, o erro mostraria a linha com os dados.
        return ["psql", "-XqAtw", "-v", "ON_ERROR_STOP=1", "-v", "VERBOSITY=terse", "-v", "SHOW_CONTEXT=never", *args]

    def consultar(self, sql):
        saida = subprocess.run(self._psql("-c", sql), env=self.env, stdin=subprocess.DEVNULL, capture_output=True, text=True)
        if saida.returncode != 0:
            raise Falha("o banco recusou: " + saida.stderr.strip())
        return saida.stdout.splitlines()

    def migracoes(self):
        """As migrações aplicadas, em ordem; nenhuma se o banco não é da plataforma."""
        if self.consultar("SELECT to_regclass('schema_migrations') IS NOT NULL") != ["t"]:
            return []
        return sorted(self.consultar("SELECT name FROM schema_migrations"))

    def objetos(self):
        return int(self.consultar(OBJETOS)[0])

    def conexoes(self):
        """Os usuários das outras conexões abertas neste banco."""
        for _ in range(5):
            if not (usuarios := self.consultar(CONEXOES)):
                break
            time.sleep(0.2)  # a consulta anterior, nossa, pode ainda estar saindo
        return usuarios

    def versao(self):
        """A versão maior do servidor."""
        return int(self.consultar("SHOW server_version_num")[0]) // 10000

    def sandboxes(self):
        return self.consultar("SELECT id FROM sandboxes")

    @contextlib.contextmanager
    def copia(self):
        """A saída do pg_dump: um retrato do instante em que ele começa."""
        # Sem donos nem permissões: o banco de destino pode ter outro usuário. As
        # extensões são do servidor, e a plataforma não usa nenhuma.
        # Os prints do navegador são imagens de prazo curto: voltariam depois de vencidos,
        # ou de o dono apagá-los. Sem eles, a lista de onde cada um saiu não serve a ninguém.
        # As gravações de sessão, pela mesma razão: a que alguém apagou não pode voltar.
        args = ["pg_dump", "--no-password", "--format=custom", "--no-owner", "--no-privileges", "--exclude-extension=*", "--exclude-table-data=public.sandbox_prints",
                "--exclude-table-data=public.print_posts", "--exclude-table-data=public.session_recordings", "--exclude-table-data=public.session_recording_chunks",
                "--lock-wait-timeout=60s"]
        dump = subprocess.Popen(args, env=self.env, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
        try:
            yield dump.stdout
            erro = dump.stderr.read().decode(errors="replace").strip()
            if dump.wait() != 0:
                raise Falha("o pg_dump falhou: " + erro)
        finally:
            encerrar(dump)


def versao_do_cliente():
    saida = subprocess.run(["pg_restore", "--version"], capture_output=True, text=True, check=True).stdout
    return int(re.search(r"(\d+)", saida)[1])


class Restauracao:
    """Uma transação aberta que recebe a cópia e só vale depois de confirmar().

    O pg_restore traduz a cópia em SQL e o psql a aplica. Com o --single-transaction
    do pg_restore, o banco valeria antes de o cofre estar gravado.
    """

    def __init__(self, banco, substituir=False, sem_automacao=False):
        self.banco, self.substituir, self.sem_automacao = banco, substituir, sem_automacao

    def __enter__(self):
        canal = {"stdout": subprocess.PIPE, "stderr": subprocess.PIPE}
        self.psql = subprocess.Popen(self.banco._psql("-f", "-"), env=self.banco.env, stdin=subprocess.PIPE, **canal)
        self.pg_restore = None
        try:
            self._enviar("BEGIN;")
            if self.substituir:
                self._enviar(ESVAZIAR)
            self.pg_restore = subprocess.Popen(
                ["pg_restore", "--no-owner", "--no-privileges", "--file=-"],
                env=self.banco.env, stdin=subprocess.PIPE, stdout=self.psql.stdin, stderr=subprocess.PIPE)
        except BaseException:
            self.__exit__()
            raise
        return self

    def _enviar(self, sql):
        try:
            self.psql.stdin.write(sql.encode() + b"\n")
            self.psql.stdin.flush()
        except BrokenPipeError:
            raise self._erro() from None

    def _erro(self):
        """O psql acaba no primeiro erro, e o pg_restore, por falta dele: a causa é a do psql."""
        with contextlib.suppress(OSError):
            self.psql.stdin.close()
        causa = self.psql.stderr.read().decode(errors="replace").strip()
        if not causa and self.pg_restore:
            encerrar_entrada(self.pg_restore)
            causa = self.pg_restore.stderr.read().decode(errors="replace").strip()
        return Falha("o banco não aceitou a cópia: " + (causa or "a conexão caiu"))

    def receber(self, dados):
        try:
            self.pg_restore.stdin.write(dados)
        except BrokenPipeError:
            raise self._erro() from None

    def aplicar(self):
        """Espera a cópia inteira, faz os ajustes e devolve as migrações que ela trouxe."""
        encerrar_entrada(self.pg_restore)
        if self.pg_restore.wait() != 0:
            raise self._erro()
        self._enviar(ajustes.sql(self.sem_automacao))
        self._enviar(f"RESET search_path;\n\\echo {MARCA}\nSELECT name FROM public.schema_migrations;\n\\echo {MARCA}")
        lidas, marcas = [], 0
        while marcas < 2:
            linha = self.psql.stdout.readline().decode().rstrip("\n")
            if not linha and self.psql.poll() is not None:
                raise self._erro()
            if linha == MARCA:
                marcas += 1
            elif marcas == 1:
                lidas.append(linha)
        return sorted(lidas)

    def confirmar(self):
        self._enviar("COMMIT;")
        self.psql.stdin.close()
        if self.psql.wait() != 0:
            raise self._erro()

    def __exit__(self, *_):
        # Sem o COMMIT, o servidor desfaz tudo quando a conexão cai.
        for processo in (self.pg_restore, self.psql):
            if processo:
                encerrar(processo)


def encerrar_entrada(processo):
    with contextlib.suppress(OSError):
        processo.stdin.close()
