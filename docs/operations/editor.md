# Abrir a sandbox no editor da sua máquina

O editor que você já usa abre a sandbox por SSH: os arquivos, o terminal, os testes e as extensões do projeto rodam nela, e não na sua máquina. O agente continua trabalhando ao lado.

Foi testado com o `ssh` e o `sftp` do OpenSSH. **Com o VS Code e o Zed de verdade ainda não**, nem com os da JetBrains. No Windows o programa ainda não existe. Quem não pode instalar nada usa o [editor no navegador](editor-no-navegador.md), com outra regra.

## Ligar na organização

Vem desligado. Quem administra abre **Configurações → Segurança** e muda:

| Regra | Campo | De fábrica |
|---|---|---|
| **Editor na máquina da pessoa** | `sandbox.editor` | Proibido |
| **Duração do acesso pelo editor** | `sandbox.editorSeconds` | 8 horas; de 15 minutos a 12 horas |

Cada time só pode proibir ou encurtar. Antes de ligar, considere que **os arquivos da sandbox podem ser copiados para a máquina da pessoa**.

## Conectar

Na sessão, escolha **Abrir no editor** (`</>`, no alto), ou use o menu da sandbox. A janela tem os três passos, com os comandos prontos para copiar.

**1. Instale o `ra-editor`**, uma vez por máquina: macOS (Apple Silicon e Intel) ou Linux (x86-64 e ARM64). O comando baixa o programa da própria plataforma com outro nome, confere a soma SHA-256 e só então o põe no lugar. Para atualizar, rode-o de novo. No macOS, use o comando, e não o navegador: um arquivo baixado pelo navegador é barrado pelo sistema, e não é preciso desligar nenhuma proteção.

**2. Crie um código** e rode, com o endereço da sua plataforma:

```sh
~/.local/bin/ra-editor connect https://agentes.example.com
```

Cole o código quando ele pedir. Ele não aparece na tela, serve uma vez e vence em 5 minutos.

**3. Abra o projeto.** O nome da sandbox no SSH é `ra-` mais o ID dela:

```sh
code --remote ssh-remote+ra-sbx-a5vl /home/dev/workspace   # VS Code, com a extensão Remote - SSH
zed ssh://ra-sbx-a5vl/home/dev/workspace                    # Zed
ssh ra-sbx-a5vl                                             # um terminal
```

Outro editor que use a configuração do OpenSSH encontra o mesmo nome.

## Rede

Na primeira conexão, o editor instala na sandbox a parte dele que roda lá. O que sai da sandbox continua passando pelo [proxy e pelos destinos liberados](rede.md), inclusive as extensões, e **nada é liberado por causa do editor**.

O mais simples é a sua máquina baixar e enviar pela conexão:

- **VS Code**, no `settings.json`:

  ```json
  { "remote.SSH.localServerDownload": "always", "remote.autoForwardPorts": false }
  ```

  A segunda opção impede que ele abra sozinho, na sua máquina, as portas que aparecem na sandbox. Para ver a aplicação, prefira o preview.
- **Zed**, no `settings.json`:

  ```json
  { "ssh_connections": [{ "host": "ra-sbx-a5vl", "upload_binary_over_ssh": true }] }
  ```

Se preferir que a sandbox baixe, quem administra pode liberar estes destinos. Confira na documentação de cada editor, porque eles mudam:

| Para | Destinos |
|---|---|
| Servidor do VS Code | `update.code.visualstudio.com`, `vscode.download.prss.microsoft.com` |
| Extensões do VS Code | `marketplace.visualstudio.com`, `*.gallerycdn.vsassets.io` |
| Servidor do Zed | `zed.dev`, `github.com`, `*.githubusercontent.com` |

O que foi recusado aparece em **Destinos recusados**, no menu da sandbox.

## Ver e cortar

O botão da sessão mostra quantos editores estão conectados. A janela lista cada máquina ligada, se está conectada e até quando vale. **Encerrar** derruba as conexões na hora. Da sua máquina:

```sh
~/.local/bin/ra-editor list
~/.local/bin/ra-editor disconnect ra-sbx-a5vl
```

Ligar e encerrar ficam na auditoria (`sandbox.editor_open` e `sandbox.editor_end`).

O acesso também acaba quando:

- o prazo vence;
- você sai da plataforma no navegador em que criou o código, ou esse login vence. **O editor não conta como uso do login:** se a organização limita o [tempo sem uso](login.md), como o perfil Restrito, com 30 minutos, quem trabalha só no editor cai. Deixe a página da sessão aberta e volte a ela de vez em quando;
- a conta é bloqueada, ou passa a precisar de um segundo fator que não tem;
- você sai do time da sandbox, ou ela muda de time;
- a regra é desligada, ou o prazo novo já passou;
- a sandbox é suspensa ou apagada;
- o control plane reinicia, é atualizado ou, com [alta disponibilidade](alta-disponibilidade.md), troca de réplica.

Em todos os casos o `ra-editor` diz que o acesso acabou e não fica tentando. Crie outro código na página da sessão. O que estava salvo continua na sandbox.

**Com um editor conectado, a sandbox não é suspensa por falta de uso.** Quando a última conexão fecha, até por uma queda da rede, a conta recomeça dali. Se o Relay reiniciar, ela recomeça da volta dele.

## O que muda na sua máquina

| Onde | O quê |
|---|---|
| `~/.local/bin/ra-editor` | O programa |
| `~/.config/remote-agents/editor/ra-<sandbox>.json` | A credencial, que só a sua conta lê (`0600`). Abre uma sandbox só e vence em horas |
| `~/.config/remote-agents/editor/ssh_config` | A configuração das sandboxes (`ra-sbx-*`), reescrita pelo programa. Continua depois que o acesso acaba, para o nome não ir ao DNS com as suas opções de sempre |
| `~/.ssh/config` | Uma linha `Include` no começo, que aponta para o arquivo acima |

Nenhuma chave é criada, e o `known_hosts` não muda. Para tirar tudo, encerre os acessos, apague a linha `Include`, a pasta e o programa.

## Segurança

- **A sandbox é tratada como hostil.** A configuração do `ra-editor` vem antes da sua e desliga, na sua máquina, o agente de chaves, as chaves, as senhas, a tela e a conexão compartilhada (`ControlMaster`).
- **O que a sua configuração soma, ele recusa.** O `ssh` junta `RemoteForward`, `LocalForward`, `DynamicForward`, `SendEnv` e `SetEnv` de todos os blocos, e nenhum outro bloco os desfaz. Se um `Host *` seu tiver um deles, a sandbox alcançaria a sua máquina ou leria a variável. Por isso o `ra-editor` lê a configuração com `ssh -G` no `connect` e a cada conexão, e não abre enquanto isso existir. Passam só `LANG`, `LC_*` e o tipo do terminal.
- **O que ele não vê:** o que está na linha de comando, como o `-D` que o editor usa ou um `-R` seu; um arquivo escolhido com `ssh -F` ou na opção do editor; e um bloco `Match` que só vale para um tipo de comando. Não use `-R` nem `-A` com essas sandboxes.
- **O editor confia no que roda nela.** Ao abrir o projeto, o VS Code pergunta se você confia na pasta. Uma extensão instalada na sua máquina, e não na sandbox, lê o que a sandbox manda. Mantenha o editor em dia.
- **Quem usa a sua máquina usa o acesso** enquanto ele vale. Não ligue uma máquina que não é sua.
- **Só o dono da sandbox se conecta.** Quem administra, quem recebeu um convite e um token de API são recusados.
- **Os commits feitos pelo editor são seus**, sem a marca do agente ([autoria no git](autoria-no-git.md)). O terminal do editor recebe as mesmas [variáveis](variaveis.md) que as sessões da sandbox.

## Limites

| O quê | Limite |
|---|---|
| Máquinas ligadas a uma sandbox | 4 |
| Conexões de cada uma | 8 |
| Comandos e portas abertos em cada conexão | 64 |
| Banda de cada conexão | 16 MiB por segundo em cada sentido |

## Se não funcionar

| O que aparece | O que fazer |
|---|---|
| Não há o botão | A regra está desligada, ou a sandbox não está ligada |
| A sandbox é de uma versão anterior | Crie outra: a que já existia não tem o servidor SSH |
| "A sua configuração do ssh entregaria algo…" | Tire as linhas que ele mostra ou, no seu `~/.ssh/config`, troque `Host *` por `Host * !ra-*`. Não precisa de outro código |
| "…precisa ser a primeira" | A linha `Include` saiu do começo do `~/.ssh/config`: apague-a e rode o `connect` de novo |
| O acesso acabou | Crie outro código e rode o `connect` de novo |
| O editor conecta e para ao instalar o servidor | Veja [Rede](#rede) |
| "Esta instalação não oferece o programa" | A imagem web é de outra versão ou foi feita à parte: use a publicada |
| Erro de certificado no `connect` | A CA da empresa precisa estar entre as do sistema da sua máquina |

Um proxy na frente da plataforma precisa aceitar WebSocket em `/api/`, como já faz para o terminal.

O porquê do desenho está no [ADR 0065](../adr/0065-editor-na-maquina-da-pessoa.md).
