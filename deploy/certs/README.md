# Certificados da empresa

Pasta para as autoridades certificadoras (CAs) próprias do seu ambiente. Vazia, nada muda.

Ela serve a redes que inspecionam o TLS (proxy corporativo) ou que têm serviços internos assinados por uma CA privada. Sem a CA, o build das imagens falha ao baixar dependências (`x509: certificate signed by unknown authority`) e os agentes não conseguem falar com a internet de dentro da sandbox (`SELF_SIGNED_CERT_IN_CHAIN`).

## Como usar

1. Copie cada CA para esta pasta, em formato PEM e com a extensão `.crt` (uma CA por arquivo).
2. Reconstrua as imagens: `make up`.

Os arquivos daqui não entram no git.

## O que acontece

- As imagens dos serviços (`go.Dockerfile`), da sandbox (`sandbox.Dockerfile`), do Docker das sandboxes (`dockerd.Dockerfile`) e da interface (`web.Dockerfile`) somam essas CAs às do sistema durante o build.
- A imagem dos serviços leva o conjunto para a imagem final: o control plane confia nelas ao falar com o provedor de Git e com o OIDC.
- A sandbox as recebe em `/etc/ssl/certs` e em `NODE_EXTRA_CA_CERTS`, então `curl`, `git`, Go, Python e os agentes em Node confiam nelas. Os blueprints e os agentes cadastrados partem da imagem da sandbox e herdam isso.
- No Compose, quem baixa a [base de falhas das imagens](../../docs/operations/seguranca-blueprints.md#rede-que-inspeciona-o-tls) as recebe também.

O proxy de saída não abre o TLS das sandboxes: ele só confere o destino. A CA é necessária quando quem inspeciona o tráfego está depois dele, na rede da empresa.
