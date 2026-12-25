# Editor no navegador

Um editor de código em outra aba, ligado à sandbox: a árvore de arquivos, a busca, a ajuda da linguagem enquanto você digita e o commit. Não precisa instalar nada. O agente continua trabalhando ao lado.

**Não tem terminal, não roda nem depura o projeto e não envia ao servidor de código:** isso continua na sessão. Foi feito para a tela de um computador; num celular ele abre, mas não é o alvo. Quem prefere o próprio editor usa [o da sua máquina](editor.md).

## Ligar na organização

Vem desligado. Quem administra abre **Configurações → Segurança** e muda:

| Regra | Campo | De fábrica |
|---|---|---|
| **Editor no navegador** | `sandbox.webEditor` | Proibido |
| **Duração do editor no navegador** | `sandbox.webEditorSeconds` | 8 horas; de 15 minutos a 12 horas |
| **Memória do editor no navegador** | `sandbox.webEditorMemoryMb` | 2 GB; de 1 a 16 GB |

Cada time só pode proibir, encurtar ou reduzir. **Proibir vale na hora:** a tela diz quantos estão abertos antes de confirmar, eles são encerrados, e o que foi salvo continua no workspace. Não depende da regra do editor na máquina.

A instalação precisa de duas coisas, e a tela diz qual falta:

| Falta | Como resolver |
|---|---|
| O domínio de preview | [Configure-o](../architecture/08-implantacao.md): cada editor tem um endereço próprio nele |
| A imagem do editor | No chart publicado ela já vem (`images.web-editor`). No Compose, veja abaixo |

No Docker Compose, a imagem é construída aqui:

```bash
make web-editor-image
echo 'CP_WEB_EDITOR_IMAGE=remote-agents/web-editor:dev' >> deploy/compose/.env
make compose-up
```

No Kubernetes, o cluster precisa do recurso `ImageVolume`, como para os agentes. Para tirar o editor da instalação, deixe `images.web-editor` vazio.

## Usar

Na sessão, escolha **Abrir no editor** (`</>`, no alto), ou use o menu da sandbox. Em **No navegador**, clique em **Iniciar o editor** e, quando estiver pronto, em **Abrir em outra aba**.

- **Salvar é automático**, um segundo depois de digitar. Um `.vscode/settings.json` no repositório pode mudar isso e outras configurações do editor.
- **Use uma aba só.** Fechá-la não perde o que foi salvo; depois de um minuto, ao abrir de novo, a ajuda da linguagem recomeça.
- **Se o agente mudar o arquivo aberto**, o editor mostra a versão nova. Se você tinha algo ainda não salvo nele, ele não grava por cima: mostra a comparação e você escolhe.
- **O commit é seu**, com o seu nome e e-mail, sem a [marca do agente](autoria-no-git.md). Está em **Source Control**, na barra da esquerda.
- **Para enviar, peça ao agente**, na sessão: "envie os commits deste branch". O envio sai pela plataforma, com as [regras de branch](politicas-de-seguranca.md).
- Os menus do editor estão em inglês.

| Linguagem | Completar, ir à definição e quem chama | Hierarquia de tipos |
|---|---|---|
| Go | Sim | Sim |
| Java | Sim, em projetos Maven | Sim |
| Python | Sim | Não |
| TypeScript e JavaScript | Sim | Não conferida |

Outras linguagens abrem com cores, sem essa ajuda. As dependências são as que a sandbox já baixou: se algo aparece como não encontrado, peça ao agente para instalar as do projeto. Projetos Gradle abrem sem a ajuda do Java.

Não há loja de extensões. As que vêm são estas, em versões fixas, e ninguém as troca pela tela.

## Quando ele acaba

- você o encerra, na mesma janela;
- não há nenhuma aba dele aberta por 15 minutos (uma aba esquecida conta como uso, até o prazo);
- o prazo vence;
- a sandbox é suspensa, apagada, trocada por outra ou muda de time;
- a conta é bloqueada ou você sai do time;
- a regra é desligada, ou o prazo novo já passou;
- a memória dele acaba;
- o control plane reinicia, é atualizado ou, com [alta disponibilidade](alta-disponibilidade.md), troca de réplica.

A janela e o próprio endereço dizem o motivo.

**Ao sair da plataforma, o acesso cai na hora**, mas o ambiente só se encerra depois de 15 minutos sem ninguém.

**Com o editor em uso, a sandbox não é suspensa por falta de uso.** Depois de encerrado, o prazo de inatividade conta do último uso. Se a plataforma reinicia, conta de quando ela voltou, onde a regra está ligada.

Abrir e encerrar ficam na [auditoria](auditoria.md) (`sandbox.web_editor_open` e `sandbox.web_editor_end`), com o motivo.

## Memória e custo

Cada editor reserva a memória da regra e 2 processadores, fora os da sandbox. Isso conta no [painel de uso](uso.md), no custo e no [orçamento](orcamento.md) do time; com o orçamento esgotado e o bloqueio ligado, ele não abre.

O que ele chegou a usar com 2 GB e 2 processadores, uma vez em cada projeto, com uma aba aberta e um arquivo em edição:

| Projeto | Pico de memória | Até completar o código |
|---|---|---|
| Este repositório: Go e TypeScript abertos juntos | 1,6 GB | 6 segundos cada |
| Java, um serviço pequeno em Maven | 0,9 a 1,4 GB | cerca de 20 segundos |
| Python, uma biblioteca média | 1,0 GB | 6 segundos |

Duas abas do mesmo editor sobem a linguagem duas vezes, e em Java isso não cabe em 2 GB. Uma aba fechada libera a memória dela em um minuto. Projetos grandes em Java pedem 3 ou 4 GB.

## Segurança

- **O editor não vê os seus segredos.** Ele roda num ambiente à parte, que recebe o workspace e mais nada: nem o login dos agentes, nem [variáveis](variaveis.md), nem credencial de git. Um segredo escrito num arquivo do workspace, porém, aparece nele, como apareceria ao agente.
- **O código do projeto executa nele.** O servidor de cada linguagem e os hooks do git rodam o que está no repositório. O que esse código alcança é o que já alcançava na sandbox: os mesmos arquivos e a [mesma rede](rede.md), sem root.
- **A falta do terminal não é uma barreira.** Ela evita confusão. Quem contém o que roda ali é o ambiente.
- **Só o dono da sandbox abre.** Quem administra, quem recebeu um convite e um token de API são recusados, e o endereço não serve a mais ninguém.
- **Nenhuma porta fica aberta.** O editor liga para a plataforma, e não o contrário.
- **Os arquivos podem ser baixados** pela tela do editor. É uma das razões de a regra vir desligada.

## Se não funcionar

| O que aparece | O que fazer |
|---|---|
| Não há o botão | As regras dos dois editores estão desligadas, ou a sandbox não está ligada |
| "a máquina desta sandbox não tem memória ou processador livre" | Espere, ou peça a quem administra para reduzir a memória da regra |
| "faltou memória" | Feche as outras abas do editor. Se continuar, o projeto pede mais: aumente a regra |
| A ajuda da linguagem não aparece | Espere a primeira análise do projeto, que em Java leva perto de meio minuto num projeto pequeno. Confira se as dependências estão baixadas |
| O endereço não abre | O domínio de preview precisa chegar à interface, com certificado válido para `*.<domínio>` e WebSocket |

O porquê do desenho está no [ADR 0068](../adr/0068-editor-no-navegador.md).
