# VM de teste na nuvem

Uma VM Linux na Magalu Cloud (`BV4-16-100`, Ubuntu 24.04 LTS, `br-se1`) para testar a plataforma com Kubernetes e microVMs. Ela só deve ficar ligada durante os testes.

## Uso

Requer o `mgc` autenticado (`mgc auth login`) e uma VM chamada `remote-agents-teste` (ou `VM_NAME=...`).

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

**Pendente de confirmação na VM real:** se esse desligamento por dentro leva o estado a `stopped`, o único que a Magalu documenta como sem cobrança. Confira com `vm.sh status` depois do primeiro desligamento automático.

## Testes

`make vm-check` roda os scripts com comandos simulados, sem tocar na nuvem.
