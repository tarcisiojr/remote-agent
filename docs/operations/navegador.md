# Navegador da sandbox

O agente abre a aplicação num navegador sem tela, dentro da sandbox: lê, clica, digita, espera, confere o console e a rede, e tira prints. O dono vê os prints na sessão. Funciona com qualquer agente. Por que é assim: [ADR 0036](../adr/0036-navegador-da-sandbox.md).

Vem desligado. Quem opera oferece a imagem, e cada blueprint escolhe usá-la.

## Oferecer na instalação

Construa a imagem na arquitetura dos seus nós (`linux/amd64` ou `linux/arm64`). São uns 480 MB, com o Chromium e as fontes do Debian, todos livres. Os avisos de licença vão junto: [se você a redistribui](#se-você-redistribui-a-imagem), confira-os.

**No Docker Compose:**

```bash
make browser-image
echo 'CP_BROWSER_IMAGE=remote-agents/browser:dev' >> deploy/compose/.env
make compose-up
```

**No Kubernetes**, com um registry que os nós alcancem:

```bash
docker buildx build --platform linux/amd64 --push \
  -t registry.example.com/remote-agents/browser:$VERSION -f deploy/images/browser.Dockerfile .
```

```yaml
images:
  browser: registry.example.com/remote-agents/browser:0.1.0
```

O cluster precisa do recurso `ImageVolume`, como para os agentes. Com `sandboxes.docker`, a imagem tem de vir do registry do cluster, em `<registry>/remote-agents/browser`: [como copiar](versoes.md#com-o-registry-do-cluster).

**Refaça a imagem com frequência**, com outra tag: é assim que chegam as correções do Chromium.

Com o verificador ligado, as falhas conhecidas dela aparecem em **Configurações → Segurança**, em "Navegador das sandboxes", para quem administra. Elas não impedem o uso, e a imagem não é assinada: vale a que está na configuração. No Kubernetes, só dá para verificá-la se ela vier do registry do cluster. Veja [segurança das imagens](seguranca-blueprints.md).

## Ligar num blueprint

No `devcontainer.json`:

```json
"customizations": { "remote-agents": { "browser": true } }
```

Vale para as sandboxes novas. Dê ao menos 2 GB de memória ao blueprint: o navegador conta no limite da sandbox, e uma página simples usa uns 120 MB.

## O que o agente pode fazer

| Ferramenta | O que faz |
|---|---|
| `browser_open` | Abre um endereço, com a largura e a altura pedidas. Abaixo de 600 pontos, imita um celular |
| `browser_read` | Lê o texto e lista onde dá para clicar ou digitar |
| `browser_click`, `browser_type` | Clica e preenche |
| `browser_wait` | Espera um texto ou um elemento, até 15 segundos |
| `browser_screenshot` | Tira um print, do que está à vista ou da página inteira |
| `browser_logs` | Traz o console, os erros de JavaScript e os pedidos de rede que falharam |

Cada sessão tem as páginas dela, com os próprios cookies: uma para a aplicação da sandbox e outra para os endereços de fora. O agente recebe a instrução de conferir a aplicação depois de mudar uma tela; para pedir algo específico, basta escrever.

## Ver os prints

Na sessão, abra **Mudanças → Prints**. A aba aparece quando há algum, também com a sandbox desligada. Dali dá para baixar, [publicar no MR](#publicar-no-mr) e apagar.

- **Só o dono da sandbox os vê.** Quem administra, os maintainers e quem acompanha a sessão não veem.
- Ficam por 7 dias. A organização muda o prazo em **Configurações → Tempos e limites**, de 1 hora a 30 dias, e o time só encurta.
- Cada sandbox guarda os 30 mais novos, e o agente tira até 10 por minuto. Eles somem com ela e não entram no [backup](backup.md). Se o agente trocar de sandbox, vão para a nova.
- A lista mostra miniaturas, com o mesmo dono e o mesmo prazo. Os prints de antes desta versão aparecem inteiros.

## Publicar no MR

Abra o print e escolha **Publicar**. A tela mostra o MR que o recebe, a conta que assina o comentário, quem poderá ver a imagem e, abaixo, a imagem inteira. **Num repositório público, qualquer pessoa na internet a vê.**

- **Confira a imagem antes.** Senha, token e dados de alguém saem junto, e nenhum filtro garante achá-los.
- **Apagar o print aqui não o tira do GitLab.** Lá, só um maintainer ou owner do projeto o apaga, [pela API de envios](https://docs.gitlab.com/api/project_markdown_uploads/).
- Aparecem até cinco MRs abertos da sandbox: os do branch dela ou da tarefa, mesmo depois de trocar de sandbox, e os vinculados do mesmo projeto. Os de forks, não. Cada print sai uma vez em cada MR.
- A imagem sai sem metadados e com um nome dado pela plataforma. Da descrição, saem os símbolos que virariam link, menção ou comando.
- Num repositório privado ou interno, o GitLab confere quem pede a imagem só se o projeto exige login para ver os anexos (*Require authentication to view media files*). Sem isso, a tela avisa que qualquer pessoa com o endereço a vê.

**No GitHub ainda não dá:** ele não documenta uma API para enviar imagens a um PR. Baixe o print e o anexe na página do PR.

### Deixar o agente publicar

Numa tarefa aberta por um gatilho, o agente pode publicar sozinho os prints que mostram o resultado. **Vem desligado, e ninguém olha a imagem antes.** Ligue só onde as telas não têm segredos nem dados de pessoas, como numa aplicação com dados de teste.

1. Em **Configurações → Segurança**, quem administra permite **Prints publicados pelo agente**. O time só pode fechar.
2. Em **Configurações → Automação**, no gatilho, escolha em **Prints no MR** até quantos o agente publica por MR, de 1 a 10. A tela diz quem verá as imagens.
3. O blueprint do gatilho precisa ter o navegador ligado.

O agente recebe a ferramenta `publish_screenshot`. Ela só aceita prints daquela sessão, no MR aberto do branch da tarefa. O comentário diz que foi o agente, e desligar o gatilho ou a regra vale na hora, também para as tarefas em curso.

**Se o repositório ficar mais aberto do que quando você ligou a opção**, por exemplo de privado para público, nada é publicado: a plataforma a desliga e avisa o dono do gatilho. Para voltar, ligue de novo, lendo quem verá as imagens.

A auditoria registra cada publicação (`print.publish`), com quem publicou, se foi o agente, o MR e quem podia ver. `print.publish_failed` mostra o que não se confirmou, com o endereço da imagem que ficou no GitLab, quando se sabe.

## Segurança

- **O navegador sai só pelo proxy**, com a [lista de rede](rede.md) do blueprint, e não alcança a rede interna. Só a própria sandbox (`localhost`) abre direto.
- **Um site de fora que o agente abre não alcança os serviços da sandbox.** A exceção é o site a que a própria aplicação leva, por link ou redirecionamento, como um login externo: ele pode chamar os serviços no `localhost` e ler o que eles permitem a outros sites (CORS e WebSocket). Se algum serviço da sandbox muda dados sem conferir quem pede, não navegue da aplicação para sites em que você não confia.
- Ele roda com o usuário da sandbox, sem permissão nova, e sem os segredos e as variáveis da pessoa. O isolamento interno do Chromium não funciona ali, e quem isola é a sandbox.
- Ele não está logado na plataforma nem em lugar nenhum. Se o agente entrar num site, o acesso vale só para aquela página e some com ela.
- **O texto da página chega ao agente marcado como conteúdo de terceiros.** Reduz o risco de ele obedecer a uma página mal-intencionada, mas não o elimina: mantenha a lista de rede curta.
- Para proibir, use **Configurações → Segurança → Navegador do agente**. Vale também para as sandboxes abertas.

## Quando não funciona

| O agente ou a pessoa vê | O que fazer |
|---|---|
| "esta instalação não oferece o navegador" | Configure a imagem, ou tire `browser` do blueprint |
| "esta sandbox foi criada sem o navegador" | Crie outra: a opção vale para sandboxes novas |
| "o proxy de saída recusou" | Peça o destino em [Rede](rede.md). Um nome que leva à rede interna não abre |
| "o navegador não iniciou" | Quem opera vê o motivo no registro do `agentd`, na sandbox. Confira se a imagem é da arquitetura dos nós |
| "a página travou" ou "não respondeu a tempo" | O agente abre o endereço de novo, numa página nova. Um script sem fim na aplicação causa isso |
| Falta de memória | Feche o que estiver pesado ou use um tamanho maior. O navegador fecha antes de derrubar a sessão |
| "este print já foi publicado" | Cada print sai uma vez em cada MR |
| "ainda não se sabe se este print saiu" | O GitLab não confirmou o comentário. Olhe o MR. Depois de 10 minutos, dá para repetir: a plataforma procura o comentário antes de fazer outro |
| "nada atende" | A aplicação não está no ar naquela porta |

## Se você redistribui a imagem

Usar a imagem dentro da empresa é uma coisa; entregá-la a outros é outra. As licenças do que vai nela têm condições para quem distribui, e quem confere isso é você, com quem cuida do assunto jurídico. A imagem traz o material para essa conferência, em `/licenses`:

- `LEIAME.txt`: cada pacote, com a versão e o pacote-fonte do Debian;
- `<pacote>`: o aviso de direitos e as licenças dele, como o Debian os publica. O do Chromium inclui os componentes de terceiros;
- `common-licenses/`: o texto completo das licenças que os avisos citam.

```bash
id=$(docker create remote-agents/browser:dev nada) && docker cp "$id:/licenses" . ; docker rm "$id"
```

Antes de entregá-la, confira:

- se os avisos seguem junto, também numa imagem derivada da sua;
- o que as licenças com copyleft pedem sobre o código-fonte, na versão exata que vai na imagem. Os pacotes-fonte ficam em [snapshot.debian.org](https://snapshot.debian.org);
- o que você acrescentou, como outras fontes: a lista só cobre o que a construção original põe.

A construção falha se faltar o aviso de algum pacote.

## O que não faz

- A pessoa não controla o navegador ao vivo. Para usar a aplicação, abra a porta pelo preview.
- Não grava vídeo, não baixa nem envia arquivos.
- Lê só o quadro principal da página, e não o que está dentro de um `iframe`.
- Janelas novas são fechadas, com aviso, e os diálogos do navegador, dispensados.
- Um certificado de CA própria da empresa não é reconhecido.
