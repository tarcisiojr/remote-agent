"""Põe o servidor de código simulado numa rede de empresa: um endereço fora das redes do
Docker, a que o proxy de saída chega por uma rota. O proxy nunca alcança as redes em que
ele mesmo está, e é nelas que o Docker poria o servidor.

  rede_interna.py endereco                 dá o endereço a este container
  rede_interna.py rota <servidor>          ensina o caminho a este container e fica de pé

Fala direto com o Linux, porque a imagem não tem o comando ip.
"""
import fcntl
import signal
import socket
import struct
import sys

ADDRESS = "10.99.0.1"
SIOCADDRT, SIOCSIFADDR = 0x890B, 0x8916
RTF_UP, RTF_GATEWAY, RTF_HOST = 1, 2, 4


def sockaddr(ip):
    return struct.pack("=HH4s8x", socket.AF_INET, 0, socket.inet_aton(ip))


def ioctl(request, data):
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as s:
        fcntl.ioctl(s, request, data)


if sys.argv[1] == "endereco":
    ioctl(SIOCSIFADDR, struct.pack("16s16s8x", b"lo:1", sockaddr(ADDRESS)))
else:
    gateway = socket.gethostbyname(sys.argv[2])
    # struct rtentry, de <linux/route.h>.
    route = struct.pack("@L16s16s16sHhLPhPLLH", 0, sockaddr(ADDRESS), sockaddr(gateway), sockaddr("255.255.255.255"),
                        RTF_UP | RTF_GATEWAY | RTF_HOST, 0, 0, 0, 0, 0, 0, 0, 0)
    ioctl(SIOCADDRT, route)
    print(f"rota para {ADDRESS} por {gateway}", flush=True)
    signal.signal(signal.SIGTERM, lambda *_: sys.exit(0))
    while True:
        signal.pause()
