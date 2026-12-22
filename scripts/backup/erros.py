"""O que os módulos do backup têm em comum: erros e sinais."""
import contextlib
import signal

SINAIS = (signal.SIGINT, signal.SIGTERM, signal.SIGHUP)


class Falha(Exception):
    """Algo que a pessoa precisa resolver. A mensagem nunca leva um segredo."""


class Interrompido(BaseException):
    """Ctrl+C ou um pedido para terminar; a limpeza ainda roda."""


def ouvir_sinais():
    def interromper(numero, _quadro):
        raise Interrompido(signal.Signals(numero).name)

    for s in SINAIS:
        signal.signal(s, interromper)


@contextlib.contextmanager
def sem_interrupcao():
    """Adia os sinais: uma limpeza pela metade é pior que esperar por ela."""
    antes = signal.pthread_sigmask(signal.SIG_BLOCK, SINAIS)
    try:
        yield
    finally:
        signal.pthread_sigmask(signal.SIG_SETMASK, antes)


def encerrar(processo):
    """Mata o processo que ficou para trás e fecha os canais dele."""
    if processo.poll() is None:
        processo.kill()
    processo.wait()
    for canal in (processo.stdin, processo.stdout, processo.stderr):
        if canal:
            with contextlib.suppress(OSError):
                canal.close()
