# 0010 — Preview das portas da sandbox pelo navegador

- **Status:** Aceito
- **Data:** 2026-12-21

## Contexto

O agente sobe a aplicação dentro da sandbox (por exemplo, `make up` e `make web-dev`), mas só ele consegue testá-la, com `curl`. A pessoa quer abrir a interface no próprio navegador, também no celular. Vários devs sobem o mesmo projeto ao mesmo tempo, com as mesmas portas. A sandbox não recebe conexões de fora (ADR 0002).

## Decisão

- **Cada sandbox tem a própria rede.** A porta 8090 de uma não colide com a de outra; nada é publicado no nó.
- **Um endereço por sandbox e porta**: `<sandbox>-<porta>.<domínio de preview>`, por exemplo `sbx-a5vl-8090.preview.empresa.dev`. O domínio é configurado uma vez, com DNS e certificado coringa.
- **O tráfego usa o túnel que já existe.** O control plane atende os endereços de preview como proxy reverso. Cada conexão vira um fluxo no Relay, e o `agentd` liga esse fluxo a `127.0.0.1:<porta>` dentro da sandbox. HTTP e WebSocket (hot reload) passam do mesmo jeito.
- **Só o dono da sandbox abre.** A interface pede um endereço à API, que devolve um link com um token de um minuto. No endereço de preview, o token vira um cookie só daquele endereço, que vale 8 horas. A cada pedido, o control plane confere que a sandbox ainda é da pessoa e está ligada. O endereço fixo (`<sandbox>-<porta>.<domínio>/`, o que o agente informa) também abre: quem chega sem o cookie, abrindo uma página, vai à plataforma, que confere a sessão e o dono e devolve o link. Pedidos que não são uma página (fetch, imagens) só recebem a recusa.
- **O preview não toca na sessão da plataforma.** O cookie da plataforma não vai para o preview (é de outro host). O cookie do preview é retirado antes de o pedido chegar à aplicação. Uma página do preview não consegue chamar a API, que exige `X-Requested-With` (preflight de CORS que a API não libera) e confere a origem dos WebSockets. Um cookie de preview plantado por outra sandbox não serve, porque o cookie diz a sandbox e a porta.
- **O agentd informa as portas abertas** (lidas de `/proc/net/tcp`), e a interface mostra cada uma com um botão para abrir. A lista deixa de fora as portas que o preview não alcança (só no IP do pod, ou em outro endereço de loopback, como o DNS do Docker) e as da faixa efêmera, sorteadas por servidores internos como o do próprio Claude Code.
- **A aplicação vê `Host: localhost:<porta>`**, como no notebook: servidores com checagem de host (Vite, Django) aceitam, e um redirecionamento para `localhost:<porta>` é traduzido para o endereço de preview.

## Alternativas consideradas

- **Porta publicada no nó ou `NodePort` por sandbox:** colide entre devs, abre portas de entrada e não passa pelo login.
- **Caminho na URL da plataforma (`/preview/<sandbox>/<porta>/`):** quebra aplicações que usam caminhos absolutos (quase todas as SPAs) e põe o código do agente na mesma origem da plataforma, com acesso à sessão.
- **Túnel na máquina do dev (`ssh -L`, extensão de IDE):** não funciona no celular.

## Consequências

- Em produção, o domínio de preview deve ser **outro domínio registrável** (por exemplo, `empresa-preview.dev`): assim, nem cookies plantados alcançam a plataforma. O [ADR 0050](0050-preview-no-convite.md) acrescenta a proteção dos nomes dos cookies e o preview de quem recebe um convite. No ambiente local e na VM de teste, os endereços ficam em `*.preview.localhost`, que o navegador resolve sozinho.
- Uma aplicação que chama outra porta por endereço absoluto (`http://localhost:8090/api`) não funciona pelo preview. O agente é orientado a usar caminhos relativos ou o proxy do servidor de desenvolvimento.
- O control plane passa a carregar o tráfego dos previews; se pesar, o proxy de preview sai para um serviço próprio, com a mesma lógica.
