#!/usr/bin/env python3
"""Backup e restauração da plataforma: o banco e os segredos do cofre, num pacote
cifrado. Como usar e o que fica de fora: docs/operations/backup.md.

Lê do ambiente as mesmas variáveis do control plane: CP_DATABASE_URL,
CP_OPENBAO_URL, OPENBAO_TOKEN e, se houver, AGENT_KEY. Só a biblioteca padrão, o
age e os clientes do Postgres.
"""
import argparse
import contextlib
import datetime
import hashlib
import hmac
import os
import pathlib
import re
import sys

import pacote
from banco import Banco, Restauracao, versao_do_cliente
from cofre import Cofre, Gravacao
from erros import Falha, Interrompido, ouvir_sinais, sem_interrupcao

AQUI = pathlib.Path(__file__).resolve().parent
RAIZ = AQUI.parents[1] if len(AQUI.parents) > 1 else AQUI
# Vai no pacote, sem os valores: é o que a pessoa precisa guardar em outro lugar.
A_PARTE = {
    "AGENT_KEY": "sem a mesma chave, as sandboxes podem não reconectar, os webhooks do GitHub e das ferramentas são recusados e os do GitLab seguem com o segredo antigo",
    "Certificado e chave da CA do Relay (Kubernetes)": "as sandboxes existentes só confiam nela",
    "Valores do chart ou .env": "endereços, login, limites, destinos de rede e o catálogo de blueprints",
    "OIDC_CLIENT_SECRET ou ADMIN_PASSWORD": "o login da instalação; pode ser trocado",
    "OPENBAO_SEAL_KEY ou as chaves do seu cofre": "abrem o cofre atual depois de um reinício; um cofre novo tem as dele",
    "RELAY_API_TOKEN": "pode ser trocado, no control plane, no Relay e no proxy de saída",
    "Chave privada do backup": "sem ela, nenhum pacote abre",
}


def variavel(nome):
    valor = os.environ.get(nome, "")
    if not valor:
        raise Falha(f"variável obrigatória ausente: {nome}")
    return valor


def migracoes_do_codigo():
    """As da imagem ou, fora dela, as do repositório."""
    for pasta in (AQUI / "migrations", RAIZ / "internal/controlplane/pgstore/migrations"):
        if nomes := sorted(f"migrations/{f.name}" for f in pasta.glob("*.sql")):
            return nomes
    raise Falha("não achei as migrações da plataforma ao lado deste script")


def versao_do_codigo():
    for arquivo in (AQUI / "Chart.yaml", RAIZ / "deploy/helm/remote-agents/Chart.yaml"):
        if arquivo.exists():
            return re.search(r'^appVersion: "?([^"\s]+)', arquivo.read_text(), re.M)[1]
    return "desconhecida"


def desconhecidas(migracoes):
    return sorted(set(migracoes) - set(migracoes_do_codigo()))


def impressao_da_chave():
    """Reconhece a AGENT_KEY sem revelá-la; None se ela não foi informada."""
    chave = os.environ.get("AGENT_KEY", "")
    return hmac.new(chave.encode(), b"remote-agents/backup", hashlib.sha256).hexdigest()[:32] if chave else None


def servicos():
    return Banco(variavel("CP_DATABASE_URL")), Cofre(variavel("CP_OPENBAO_URL"), variavel("OPENBAO_TOKEN"))


# ---------------------------------------------------------------- criar


@contextlib.contextmanager
def arquivo_novo(pasta, nome):
    """O arquivo só ganha o nome final inteiro; em falha, não sobra nada."""
    parcial = pasta / f".{nome}.parcial"
    try:
        descritor = os.open(parcial, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    except OSError as err:
        raise Falha(f"não consigo escrever em {pasta}: {err.strerror}") from None
    try:
        with os.fdopen(descritor, "wb") as arquivo:
            yield arquivo
            os.fsync(arquivo.fileno())
        parcial.rename(pasta / nome)
        # O nome novo só resiste a uma queda de energia com a pasta gravada.
        descritor = os.open(pasta, os.O_RDONLY)
        try:
            os.fsync(descritor)
        finally:
            os.close(descritor)
    finally:
        with sem_interrupcao():
            parcial.unlink(missing_ok=True)


def criar(args):
    chaves = (args.chave or os.environ.get("BACKUP_RECIPIENT", "")).replace(",", " ").split()
    if not chaves:
        raise Falha("falta a chave pública que cifra o pacote (BACKUP_RECIPIENT ou --chave)")
    banco, cofre = servicos()
    migracoes = banco.migracoes()
    if not migracoes:
        raise Falha("CP_DATABASE_URL não aponta para um banco da plataforma")
    if novas := desconhecidas(migracoes):
        avisar(f"o banco é de uma versão mais nova que esta ferramenta ({novas[-1]}): restaure com a ferramenta da versão instalada")
    try:
        cofre.renovar()
    except Falha as err:
        avisar(f"o token do cofre não foi renovado: {err}")
    agora = datetime.datetime.now(datetime.timezone.utc)
    nome = f"remote-agents-{agora:%Y%m%d-%H%M%S}.tar.age"
    with arquivo_novo(args.pasta, nome) as arquivo, pacote.Escrita(arquivo, chaves) as escrita:
        # O banco antes do cofre: o que nascer entre os dois vira um segredo sem
        # dono, que não faz mal. Na ordem inversa, seria um registro sem segredo.
        with banco.copia() as saida:
            escrita.banco(saida)
        segredos = cofre.tudo()
        escrita.cofre(segredos)
        if banco.migracoes() != migracoes:
            raise Falha("a plataforma foi atualizada durante a cópia: rode de novo")
        escrita.terminar({
            "criado_em": agora.isoformat(timespec="seconds"),
            "plataforma": versao_do_codigo(),
            "postgres": banco.versao(),
            "migracoes": migracoes,
            "segredos": len(segredos),
            "impressao_da_agent_key": impressao_da_chave(),
            "guardar_a_parte": A_PARTE,
        })
    print(f"pacote criado: {args.pasta / nome} (migração {ultima(migracoes)}, {len(segredos)} segredos)")
    mostrar_a_parte(A_PARTE)


# ---------------------------------------------------------------- verificar e restaurar


def ultima(migracoes):
    return pathlib.PurePath(migracoes[-1]).stem


def conferir(arquivo, identidade):
    manifesto, segredos = pacote.ler(arquivo, identidade)
    migracoes = manifesto.get("migracoes")
    if not migracoes or not isinstance(migracoes, list) or not all(isinstance(m, str) for m in migracoes):
        raise Falha("o manifesto não diz a versão do banco")
    if not isinstance(manifesto.get("guardar_a_parte", {}), dict):
        raise Falha("o manifesto é inválido")
    if novas := desconhecidas(migracoes):
        raise Falha(f"o pacote é de uma versão mais nova ({manifesto.get('plataforma')}, migração {ultima(novas)}) que este código "
                    f"({versao_do_codigo()}): use a ferramenta e a plataforma daquela versão")
    print(f"pacote íntegro: {manifesto.get('criado_em')}, versão {manifesto.get('plataforma')}, "
          f"migração {ultima(migracoes)}, {len(segredos)} segredos")
    return manifesto, segredos


def verificar(args):
    with abrir(args.pacote) as arquivo:
        manifesto, _ = conferir(arquivo, legivel(args.identidade))
    mostrar_a_parte(manifesto.get("guardar_a_parte", {}))


def conferir_destino(banco, segredos, atuais, substituir):
    """Recusa o destino que não serve, antes de tocar nele."""
    if banco.versao() < versao_do_cliente():
        raise Falha(f"o Postgres de destino ({banco.versao()}) é mais antigo que esta ferramenta ({versao_do_cliente()}): use um servidor mais novo")
    if abertas := banco.conexoes():
        raise Falha(f"há {len(abertas)} conexões abertas no banco de destino (usuários: {', '.join(sorted(set(abertas)))}): "
                    "pare o control plane e feche as outras antes de restaurar")
    if substituir:
        if atuais and not banco.objetos():
            avisar("o banco de destino é novo, mas o cofre já está em uso: não dá para saber por aqui se um control plane "
                   "ligado a outro banco ainda o usa")
        return
    if banco.objetos():
        raise Falha("o banco de destino não está vazio: use um novo, ou --substituir para apagar o que há nele")
    # Um segredo igual ao do pacote é sobra de uma restauração interrompida.
    if any(segredos.get(caminho) != dados for caminho, dados in atuais.items()):
        raise Falha("o cofre de destino já tem segredos da plataforma: use um novo, ou --substituir para trocá-los")


def restaurar(args):
    identidade = legivel(args.identidade)
    with abrir(args.pacote) as arquivo:
        manifesto, segredos = conferir(arquivo, identidade)
        original, atual = manifesto.get("impressao_da_agent_key"), impressao_da_chave()
        if original and atual and original != atual:
            avisar("a AGENT_KEY deste ambiente não é a da cópia: as sandboxes antigas podem não reconectar, os webhooks do GitHub e das ferramentas são recusados e os do GitLab seguem com o segredo antigo")
        banco, cofre = servicos()
        atuais = cofre.tudo()
        conferir_destino(banco, segredos, atuais, args.substituir)
        gravacao = Gravacao(cofre, segredos, atuais)
        with Restauracao(banco, args.substituir, args.sem_automacao) as transacao:
            relido, _ = pacote.ler(arquivo, identidade, transacao.receber)
            if relido != manifesto or transacao.aplicar() != manifesto["migracoes"]:
                raise Falha("a cópia do banco não corresponde ao manifesto")
            # O cofre antes do COMMIT: se ele falhar, o banco nem chega a valer.
            confirmando = False
            try:
                gravacao.gravar()
                with sem_interrupcao():
                    confirmando = True
                    transacao.confirmar()
                    print(f"restaurado: banco na migração {ultima(manifesto['migracoes'])} e {len(segredos)} segredos")
            except BaseException as err:
                if not confirmando:
                    desfazer(gravacao)
                elif isinstance(err, Falha):
                    # O COMMIT pode ter valido: tirar os segredos deixaria registros sem eles.
                    raise Falha(f"{err}\nNão dá para saber se o banco foi gravado, e os segredos ficaram no cofre. "
                                "Se o banco estiver vazio, rode de novo.") from None
                raise
    if args.substituir:
        try:
            gravacao.apagar_sobras()
        except (Falha, Interrompido):
            avisar("o banco e os segredos do pacote já valem; só ficaram no cofre segredos antigos, que o pacote não tem. "
                   "Para apagá-los, rode o mesmo comando de novo antes de ligar a plataforma")
            raise
    if args.sem_automacao:
        print("agendamentos pausados, reservas zeradas e webhooks antigos desligados")
    print("antes de ligar a plataforma, compare as sandboxes e copie os workspaces que importam (docs/operations/backup.md)")
    mostrar_a_parte(manifesto.get("guardar_a_parte", {}))


def desfazer(gravacao):
    with sem_interrupcao():
        if gravacao.mexidos:
            avisar("falhou no meio: desfazendo o que foi gravado no cofre")
        if restou := gravacao.desfazer():
            avisar("o cofre não respondeu, e estes segredos ficaram nele (rodar a mesma restauração de novo resolve):\n  " + "\n  ".join(restou))


def abrir(caminho):
    try:
        return open(caminho, "rb")
    except OSError as err:
        raise Falha(f"não consigo ler o pacote {caminho}: {err.strerror}") from None


def legivel(identidade):
    if not os.access(identidade, os.R_OK):
        raise Falha(f"não consigo ler a chave privada {identidade}")
    return identidade


# ---------------------------------------------------------------- depois de restaurar


def sandboxes(_args):
    """Compara as do banco com as que existem, lidas da entrada padrão."""
    existentes = set(sys.stdin.read().split())
    registradas = set(Banco(variavel("CP_DATABASE_URL")).sandboxes())
    for titulo, ids in (("só no banco (perderam o workspace, ou ele está em outro lugar)", registradas - existentes),
                        ("só no Docker ou no Kubernetes (criadas depois da cópia)", existentes - registradas)):
        print(f"{titulo}: {len(ids)}")
        for sandbox in sorted(ids):
            print(f"  {sandbox}")


# ---------------------------------------------------------------- linha de comando


def avisar(texto):
    print(f"aviso: {texto}", file=sys.stderr)


def mostrar_a_parte(itens):
    print("não estão no pacote; guarde à parte:")
    for nome, motivo in itens.items():
        print(f"  {nome}: {motivo}")


def argumentos(argv):
    parser = argparse.ArgumentParser(prog="backup", description="Backup e restauração da plataforma.")
    comandos = parser.add_subparsers(required=True, metavar="comando")
    c = comandos.add_parser("criar", help="copia o banco e o cofre para um pacote cifrado")
    c.add_argument("--pasta", type=pathlib.Path, default=pathlib.Path("/pacotes"), help="onde gravar (padrão: /pacotes)")
    c.add_argument("--chave", help="chaves públicas do age, separadas por vírgula (padrão: BACKUP_RECIPIENT)")
    c.set_defaults(executar=criar)
    for nome, executar, ajuda in (("verificar", verificar, "abre o pacote e confere, sem restaurar"),
                                  ("restaurar", restaurar, "restaura num banco e num cofre vazios")):
        c = comandos.add_parser(nome, help=ajuda)
        c.add_argument("pacote", type=pathlib.Path)
        c.add_argument("--identidade", default="/chave", help="arquivo com a chave privada do age (padrão: /chave)")
        c.set_defaults(executar=executar)
    c.add_argument("--substituir", action="store_true", help="apaga as tabelas e os segredos que houver no destino")
    c.add_argument("--sem-automacao", action="store_true", help="pausa os agendamentos e desliga os gatilhos do banco restaurado")
    c = comandos.add_parser("sandboxes", help="compara as sandboxes do banco com os ids da entrada padrão")
    c.set_defaults(executar=sandboxes)
    return parser.parse_args(argv)


def main(argv=None):
    args = argumentos(argv)
    ouvir_sinais()
    try:
        args.executar(args)
    except Falha as err:
        print(f"erro: {err}", file=sys.stderr)
        return 1
    except Interrompido as err:
        print(f"interrompido ({err})", file=sys.stderr)
        return 130
    return 0


if __name__ == "__main__":
    sys.exit(main())
