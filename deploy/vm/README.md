# VM de teste

Instala a plataforma com Kubernetes e microVMs numa VM Linux, em qualquer provedor ou hipervisor. Se ela é cobrada por hora, deixe-a ligada só durante os testes.

## Requisitos

- Ubuntu 24.04 LTS em x86-64, com acesso por SSH e `sudo`.
- `/dev/kvm` disponível: numa VM, isso exige virtualização aninhada. O `setup.sh` confere antes de instalar.
- 4 CPUs, 16 GB de memória e 100 GB de disco. O `setup.sh` reserva 60 GB para as sandboxes (`SANDBOX_DISK_GB` muda).
- No firewall, só o SSH liberado, e só para quem administra a VM.

## Instalação do zero

Copie o código para a VM e rode, como root, na raiz dele:

```sh
sh deploy/vm/setup.sh                              # k3s, Calico, discos e Kata (~4 min)
sh deploy/vm/install.sh                            # constrói as imagens e instala a plataforma (~6 min)
python3 deploy/vm/test-isolation.py                # prova o isolamento (~3 min); aceita alvos extras ip:porta
```

### Redes internas que a sandbox não pode alcançar

O proxy de saída já bloqueia as faixas privadas usuais (`egress.blockedCIDRs`, em `values.yaml`) e a rede em que a VM está. **Há provedores cuja rede privada usa uma faixa incomum, até de endereços públicos**: sem declará-la, uma sandbox alcançaria, pelo proxy, outras máquinas da mesma conta. Confira a faixa da rede privada no provedor e, se ela não estiver em `values.yaml`, informe-a inteira:

```sh
BLOCKED_CIDRS="198.51.100.0/24" sh deploy/vm/install.sh   # várias: separe por espaço
python3 deploy/vm/test-isolation.py 198.51.100.20:22       # outra máquina dessa rede: não pode abrir
```

Basta informar uma vez: as próximas execuções do `install.sh` mantêm tudo o que a instalação já bloqueia. Informe de novo se reinstalar do zero.

### Depois de instalar

As imagens são construídas num Docker dentro de uma microVM, não no host. Depois, `vm.sh tunnel` abre a interface em <http://localhost:8443>. **O login é o de desenvolvimento**: quem chega à interface entra como administrador, por isso ela só escuta em localhost.

Nesta instalação não há OpenBao, então as configurações que guardam segredos ficam indisponíveis até rodar o `public.sh`.

## Acesso pelo navegador, sem túnel

```sh
sudo sh deploy/vm/public.sh 203-0-113-9.sslip.io   # o IP público da VM, com hifens
```

Instala login (Keycloak), cofre (OpenBao) e um proxy HTTPS com certificado do Let's Encrypt. Libere antes a entrada TCP 443 no firewall da VM.

- Um usuário, `ra-admin`. A senha inicial fica em `/var/lib/remote-agents/senha-inicial` e precisa ser trocada no primeiro acesso. Dez erros seguidos bloqueiam a conta por um tempo.
- Só a interface, os webhooks e as páginas de login ficam expostos. O console do Keycloak, o cofre, o banco e o cluster não.
- O endereço contém o IP e aparece nos registros públicos de certificados: conte com varreduras.
- É uma VM de teste, com um nó só e sem cópia de segurança: não guarde nela o que não possa perder.

## Uso

O `vm.sh` não conhece nenhum provedor: ele recebe o destino do SSH e os comandos que ligam, desligam e consultam a VM.

| Variável | Conteúdo | Usada por |
|---|---|---|
| `VM_SSH` | `usuario@endereço` ou um `Host` do `~/.ssh/config` | `ssh`, `tunnel`, `keep`, `install` |
| `VM_STATUS_CMD` | Comando que escreve `running` ou `stopped`; outro texto conta como transição | `up`, `down`, `status` |
| `VM_START_CMD`, `VM_STOP_CMD` | Comandos que ligam e desligam | `up`, `down` |
| `VM_PORTS` | Portas do túnel (padrão `8443`) | `tunnel` |

Guarde-as num arquivo fora do repositório e carregue-o antes de usar. Por exemplo, com uma VM do libvirt:

```sh
# ~/.config/remote-agents-vm.env (carregue com: . ~/.config/remote-agents-vm.env)
export VM_SSH=ubuntu@203.0.113.9
export VM_STATUS_CMD='LC_ALL=C virsh domstate ra-teste | sed "s/shut off/stopped/"'
export VM_START_CMD='virsh start ra-teste'
export VM_STOP_CMD='virsh shutdown ra-teste'
```

Num provedor de nuvem, use a CLI dele e identifique a VM pelo ID, não por um nome que outra possa ter. Se a CLI usa outros nomes de estado, traduza-os como no exemplo. Sem os comandos, `ssh`, `tunnel`, `keep` e `install` funcionam só com `VM_SSH`.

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
| SSH, túnel ou interface aberta no navegador | Continua ligada |
| 30 minutos sem conexão | Desliga |
| 10 horas ligada, mesmo com conexão | Desliga |
| Dentro do prazo de `keep` (até 24 h) | Continua ligada |

A VM não recebe credencial do provedor: ela desliga o próprio sistema operacional. Assim, quem escapar de uma sandbox não ganha acesso à conta.

Antes de contar com isso para economizar, confira no seu provedor:

- se uma VM desligada por dentro deixa de ser cobrada (em alguns, só o desligamento pela API libera a máquina; use `vm.sh down`);
- se o IP público continua o mesmo ao religar. Se mudar, atualize `VM_SSH`.

## Testes

`make vm-check` roda os scripts com comandos simulados, sem VM nem provedor.
