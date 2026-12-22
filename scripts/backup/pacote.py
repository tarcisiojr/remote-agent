"""O pacote de backup: um tar cifrado com o age.

    formato          a versão deste formato
    banco/000001…    a saída do pg_dump, em pedaços
    cofre.json       {caminho: dados} dos segredos
    manifesto.json   versões, data e a soma SHA-256 de cada arquivo

O manifesto vem no fim e o banco, em pedaços, para que tudo passe por memória e
canais entre processos: nada em claro chega ao disco.
"""
import contextlib
import hashlib
import io
import json
import subprocess
import tarfile

from erros import Falha, encerrar

FORMATO = 1
PEDACO = 4 << 20
# Bem acima do real: só impede que um pacote forjado esgote a memória.
MAIOR_ARQUIVO = 512 << 20


def _pedaco(numero):
    return f"banco/{numero:06d}"


class Escrita:
    """Escreve o pacote em destino, cifrado para as chaves públicas."""

    def __init__(self, destino, chaves):
        args = ["age", "--encrypt"]
        for chave in chaves:
            args += ["--recipient", chave]
        self.age = subprocess.Popen(args, stdin=subprocess.PIPE, stdout=destino, stderr=subprocess.PIPE)
        self.somas = {}

    def __enter__(self):
        try:
            self.tar = tarfile.open(fileobj=self.age.stdin, mode="w|", format=tarfile.USTAR_FORMAT)
            self._juntar("formato", str(FORMATO).encode())
        except BaseException:
            encerrar(self.age)
            raise
        return self

    def _juntar(self, nome, dados):
        info = tarfile.TarInfo(nome)
        info.size, info.mode = len(dados), 0o600
        try:
            self.tar.addfile(info, io.BytesIO(dados))
        except BrokenPipeError:
            raise Falha(self._erro()) from None
        self.somas[nome] = {"bytes": len(dados), "sha256": hashlib.sha256(dados).hexdigest()}

    def _erro(self):
        return "o age não cifrou o pacote: " + self.age.stderr.read().decode(errors="replace").strip()

    def banco(self, saida):
        numero = 0
        while dados := saida.read(PEDACO):
            numero += 1
            self._juntar(_pedaco(numero), dados)

    def cofre(self, segredos):
        self._juntar("cofre.json", json.dumps(segredos, ensure_ascii=False).encode())

    def terminar(self, manifesto):
        completo = {"formato": FORMATO, **manifesto, "arquivos": dict(self.somas)}
        self._juntar("manifesto.json", json.dumps(completo, ensure_ascii=False, indent=1).encode())
        try:
            self.tar.close()
            self.age.stdin.close()
        except BrokenPipeError:
            raise Falha(self._erro()) from None
        if self.age.wait() != 0:
            raise Falha(self._erro())

    def __exit__(self, *_):
        encerrar(self.age)
        # Sem isto, o tar tentaria escrever o resto ao ser recolhido da memória.
        with contextlib.suppress(OSError, ValueError):
            self.tar.close()


def _abrir(arquivo, identidade):
    arquivo.seek(0)
    return subprocess.Popen(["age", "--decrypt", "--identity", identidade],
                            stdin=arquivo, stdout=subprocess.PIPE, stderr=subprocess.PIPE)


def _conferir_fim(age):
    """Só o fim da leitura prova que o pacote está inteiro: o age confere cada bloco."""
    with contextlib.suppress(OSError):
        while age.stdout.read(1 << 20):
            pass
    erro = age.stderr.read().decode(errors="replace").strip()
    if age.wait() == 0:
        return
    if "no identity matched" in erro:
        raise Falha("a chave privada não é a deste pacote")
    raise Falha(f"o age não abriu o pacote (corrompido, incompleto ou chave ilegível): {erro}")


def _arquivos(tar):
    for info in tar:
        if not info.isreg() or info.size > MAIOR_ARQUIVO:
            raise Falha(f"o pacote tem uma entrada inesperada: {info.name[:80]!r}")
        yield info.name, tar.extractfile(info).read()


def ler(arquivo, identidade, ao_ler_pedaco=lambda dados: None):
    """Lê e confere o pacote inteiro; devolve (manifesto, segredos).

    ao_ler_pedaco recebe os pedaços do banco, em ordem, ANTES da conferência
    final: quem os aplica só pode torná-los definitivos depois que ler() voltar.
    """
    age = _abrir(arquivo, identidade)
    try:
        somas, segredos, manifesto, pedacos = {}, None, None, 0
        try:
            with tarfile.open(fileobj=age.stdout, mode="r|") as tar:
                for nome, dados in _arquivos(tar):
                    if manifesto is not None:
                        raise Falha("o pacote continua depois do manifesto")
                    if not somas and nome != "formato":
                        raise Falha("não é um pacote de backup da plataforma")
                    if nome == "formato" and dados != str(FORMATO).encode():
                        raise Falha(f"o formato do pacote é {dados[:20].decode(errors='replace')!r}, e este código só lê o {FORMATO}: "
                                    "use a ferramenta da versão que o criou")
                    if nome == "manifesto.json":
                        manifesto = json.loads(dados)
                        continue
                    somas[nome] = {"bytes": len(dados), "sha256": hashlib.sha256(dados).hexdigest()}
                    if nome == _pedaco(pedacos + 1):
                        pedacos += 1
                        ao_ler_pedaco(dados)
                    elif nome == "cofre.json":
                        segredos = json.loads(dados)
                    elif nome != "formato":
                        raise Falha(f"o pacote tem uma entrada inesperada: {nome[:80]!r}")
        except (tarfile.TarError, ValueError) as err:
            _conferir_fim(age)  # se a causa for o age, é dele a melhor explicação
            raise Falha(f"o conteúdo do pacote é inválido: {type(err).__name__}") from None
        _conferir_fim(age)
        if manifesto is None or segredos is None or pedacos == 0:
            raise Falha("o pacote está incompleto")
        if not isinstance(manifesto, dict) or not isinstance(segredos, dict):
            raise Falha("o conteúdo do pacote é inválido")
        if manifesto.get("arquivos") != somas:
            raise Falha("as somas do pacote não conferem com o manifesto")
        return manifesto, segredos
    finally:
        encerrar(age)
