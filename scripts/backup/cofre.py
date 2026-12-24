"""Os segredos da plataforma, pela API KV v2 do OpenBao ou do Vault."""
import json
import time
import urllib.error
import urllib.parse
import urllib.request

from erros import Falha

# Onde o control plane os guarda (internal/controlplane/secrets).
MOTOR, PREFIXO = "secret", "remote-agents"
# As variáveis de time e as de um repositório não entram no pacote: restaurá-las
# reviveria um segredo apagado ou trocado depois da cópia (ajustes.py apaga as linhas).
# Pela mesma razão, os cabeçalhos dos servidores MCP, que ajustes.py desliga, e os segredos
# dos canais de chat, que ele apaga. A chave das gravações de sessão também fica: sem elas no
# pacote, só serviria para abrir as de um banco copiado por outro caminho.
FORA = ("variables/", "mcp/", "chat/", "recordings/")
PRAZO = 15


class _SemDesvio(urllib.request.HTTPRedirectHandler):
    """Seguir um desvio mandaria o token a outro endereço."""

    def redirect_request(self, *_):
        return None


def _erros(resposta):
    """A lista de erros do cofre; num caminho que só não existe, ela vem vazia."""
    try:
        return json.loads(resposta.read()).get("errors")
    except (OSError, ValueError, AttributeError):
        return ["resposta ilegível"]


class Cofre:
    def __init__(self, url, token):
        self.base = url.rstrip("/")
        self.token = token
        self.http = urllib.request.build_opener(_SemDesvio)

    def renovar(self):
        """Um token periódico expira se ninguém o renova, e o backup agendado pararia."""
        self._chamar("POST", "auth/token/renew-self", {})

    def _pedir(self, metodo, tipo, caminho, corpo=None):
        """Devolve o campo data da resposta, ou None se o caminho não existe."""
        resposta = self._chamar(metodo, f"{MOTOR}/{tipo}/{PREFIXO}/{urllib.parse.quote(caminho)}", corpo)
        try:
            return resposta and resposta["data"]
        except (KeyError, TypeError):
            raise Falha("a resposta do cofre não é da API KV v2") from None

    def _chamar(self, metodo, caminho, corpo=None):
        url = f"{self.base}/v1/{caminho}"
        dados = None if corpo is None else json.dumps(corpo).encode()
        pedido = urllib.request.Request(url, dados, {"X-Vault-Token": self.token}, method=metodo)
        try:
            with self.http.open(pedido, timeout=PRAZO) as resposta:
                conteudo = resposta.read()
        except urllib.error.HTTPError as err:
            with err:
                erros = _erros(err)
            if err.code == 404 and not erros:
                return None
            if err.code == 404:
                raise Falha(f"o cofre não tem o motor KV v2 em {MOTOR}/") from None
            if err.code == 403:
                raise Falha(f"o token do cofre não pode {metodo} em {caminho.partition(PREFIXO)[0]}: confira a política dele") from None
            if err.code in (301, 302, 307, 308):
                raise Falha("o cofre desviou o pedido: aponte CP_OPENBAO_URL para o endereço final") from None
            raise Falha(f"o cofre respondeu {err.code}") from None
        except (OSError, ValueError, urllib.error.URLError) as err:
            raise Falha(f"cofre fora do ar: {getattr(err, 'reason', err)}") from None
        try:
            return json.loads(conteudo) if conteudo else {"data": {}}
        except ValueError:
            raise Falha("a resposta do cofre não é JSON") from None

    def ler(self, caminho):
        """Os dados da versão atual, ou None se não há."""
        resposta = self._pedir("GET", "data", caminho)
        return resposta and resposta.get("data")

    def gravar(self, caminho, dados):
        self._pedir("POST", "data", caminho, {"data": dados})

    def apagar(self, caminho):
        """Apaga o segredo e todas as versões dele."""
        self._pedir("DELETE", "metadata", caminho)

    def caminhos(self, pasta=""):
        resposta = self._pedir("LIST", "metadata", pasta)
        for nome in (resposta or {}).get("keys", []):
            if nome.endswith("/"):
                yield from self.caminhos(pasta + nome)
            else:
                yield pasta + nome

    def para_o_pacote(self):
        """{caminho: dados} do que a restauração pode trazer de volta."""
        return self._ler(c for c in self.caminhos() if not c.startswith(FORA))

    def tudo(self):
        """{caminho: dados} de todos os segredos da plataforma."""
        return self._ler(self.caminhos())

    def _ler(self, caminhos):
        lidos = ((c, self.ler(c)) for c in caminhos)
        # Um segredo apagado entre a lista e a leitura não existe mais.
        return {c: dados for c, dados in lidos if dados is not None}


class Gravacao:
    """Grava os segredos do pacote e sabe desfazer, se a restauração falhar."""

    def __init__(self, cofre, novos, atuais):
        self.cofre, self.novos, self.atuais = cofre, novos, atuais
        self.mexidos = []

    def gravar(self):
        for caminho, dados in self.novos.items():
            if self.atuais.get(caminho) != dados:
                # Antes do pedido: ele pode valer mesmo se a resposta não chegar.
                self.mexidos.append(caminho)
                self.cofre.gravar(caminho, dados)

    def desfazer(self, tentativas=15, pausa=2):
        """Volta ao que havia; devolve os caminhos que não conseguiu."""
        while self.mexidos:
            caminho = self.mexidos[-1]
            try:
                if caminho in self.atuais:
                    self.cofre.gravar(caminho, self.atuais[caminho])
                else:
                    self.cofre.apagar(caminho)
                self.mexidos.pop()
            except Falha:
                tentativas -= 1
                if tentativas <= 0:
                    break
                time.sleep(pausa)
        return self.mexidos

    def apagar_sobras(self):
        """Tira o que não está no pacote; só depois de o banco valer."""
        for caminho in self.atuais.keys() - self.novos.keys():
            self.cofre.apagar(caminho)
