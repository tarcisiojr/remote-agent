# Navegador da sandbox

O agente abre a aplicação num navegador sem tela, dentro da sandbox: lê, clica, digita, espera, confere o console e a rede, e tira prints. O dono vê os prints na sessão. Funciona com qualquer agente. Por que é assim: [ADR 0036](../adr/0036-navegador-da-sandbox.md).

Vem desligado. Quem opera oferece a imagem, e cada blueprint escolhe usá-la.

## Oferecer na instalação

Construa a imagem na arquitetura dos seus nós (`linux/amd64` ou `linux/arm64`). São uns 480 MB, com o Chromium e as fontes do Debian, todos livres. As licenças vão junto.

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

**Refaça a imagem com frequência**, com outra tag: é assim que chegam as correções do Chromium. A plataforma a verifica contra falhas conhecidas, como as outras: [segurança das imagens](seguranca-blueprints.md).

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

Cada sessão tem a página dela, com os próprios cookies. O agente recebe a instrução de conferir a aplicação depois de mudar uma tela; para pedir algo específico, basta escrever.

## Ver os prints

Na sessão, abra **Mudanças → Prints**. A aba aparece quando há algum, também com a sandbox desligada. Dali dá para baixar, anexar ao MR ou PR e apagar.

- **Só o dono da sandbox os vê.** Quem administra, os maintainers e quem acompanha a sessão não veem.
- Ficam por 7 dias. A organização muda o prazo em **Configurações → Tempos e limites**, de 1 hora a 30 dias, e o time só encurta.
- Cada sandbox guarda os 30 mais novos. Eles somem com ela e não entram no [backup](backup.md).

## Segurança

- **O navegador sai só pelo proxy**, com a [lista de rede](rede.md) do blueprint, e não alcança a rede interna. Só a própria sandbox (`localhost`) abre direto.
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
| Falta de memória | Feche o que estiver pesado ou use um tamanho maior. O navegador fecha antes de derrubar a sessão |
| "nada atende" | A aplicação não está no ar naquela porta |

## O que não faz

- A pessoa não controla o navegador ao vivo. Para usar a aplicação, abra a porta pelo preview.
- Não grava vídeo, não baixa nem envia arquivos.
- Lê só o quadro principal da página, e não o que está dentro de um `iframe`.
- Janelas novas são fechadas, com aviso, e os diálogos do navegador, dispensados.
- Um certificado de CA própria da empresa não é reconhecido.
