# VM de teste na nuvem

Uma VM Linux na Magalu Cloud (`BV4-16-100`, Ubuntu 24.04 LTS, `br-se1`) para testar a plataforma com Kubernetes e microVMs. Ela só deve ficar ligada durante os testes.

## Instalação do zero

Copie o código para a VM e rode, como root, na raiz dele:

```sh
sh deploy/vm/setup.sh                              # k3s, Calico, discos e Kata (~4 min)
sh deploy/vm/install.sh                            # constrói as imagens e instala a plataforma (~6 min)
python3 deploy/vm/test-isolation.py                # prova o isolamento (~3 min); aceita alvos extras ip:porta
```

As imagens são construídas num Docker dentro de uma microVM, não no host. Depois, `vm.sh tunnel` abre a interface em <http://localhost:8443>. **O login é o de desenvolvimento**: quem chega à interface entra como administrador, por isso ela só escuta em localhost.

Nesta instalação não há OpenBao, então as configurações que guardam segredos ficam indisponíveis.

## Uso

Requer o `mgc` autenticado (`mgc auth login`) e uma VM chamada `poc-remote-agent` (ou `VM_NAME=...`).

```sh
deploy/vm/vm.sh install   # uma vez: instala o desligamento automático na VM
deploy/vm/vm.sh up        # liga
deploy/vm/vm.sh tunnel    # acessa pela máquina local, sem abrir portas na internet
deploy/vm/vm.sh keep 6    # não desliga sozinha nas próximas 6 h (agente trabalhando sem ninguém conectado)
deploy/vm/vm.sh down      # desliga e confirma que o estado virou "stopped"
```

## Desligamento automático

A cada 5 minutos, a própria VM decide se continua ligada:

| Situação | Resultado |
|---|---|
| SSH ou túnel aberto | Continua ligada |
| 30 minutos sem conexão | Desliga |
| 10 horas ligada, mesmo com conexão | Desliga |
| Dentro do prazo de `keep` (até 24 h) | Continua ligada |

A VM não recebe chave da Magalu: ela desliga o próprio sistema operacional. Assim, quem escapar de uma sandbox não ganha acesso à conta.

Confirmado na VM real: cerca de um minuto depois do desligamento por dentro, o estado na Magalu vira `stopped`, que a documentação deles lista como sem cobrança. O IP público foi mantido ao religar.

## Testes

`make vm-check` roda os scripts com comandos simulados, sem tocar na nuvem.
