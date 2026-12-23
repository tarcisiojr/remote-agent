# 0032 — O proxy de saída confere o endereço, e o nome exato vale mais que o curinga

- **Status:** Aceito
- **Data:** 2026-12-23

## Contexto

O proxy de saída conferia só o nome do destino. Quem controla o DNS de um domínio liberado, inclusive um subdomínio coberto por um curinga, podia apontá-lo para os metadados da nuvem, o banco, o cofre ou a máquina. No Kubernetes, a NetworkPolicy do chart já barrava; no Docker, nada barrava.

Recusar toda a rede interna pararia quem usa um servidor de git da empresa, que costuma ter um endereço privado e está liberado de propósito.

## Decisão

- **O IP é conferido no momento da conexão**, depois do DNS, em todo caminho do proxy: HTTPS, HTTP, o espelho de módulos Go com os redirecionamentos dele e a porta da base de falhas. De um nome com vários endereços, só os permitidos são usados.
- **Nunca se alcança, nem com exceção:** a própria máquina, link-local, multicast, os metadados das nuvens e as redes em que o proxy está. É nelas que ficam o banco, o cofre e as sandboxes.
- **As faixas privadas (RFC 1918, CGNAT e ULA) dependem de quem liberou.** Um nome exato foi escolhido por alguém que conhece aquele servidor: passa. Um curinga libera nomes que ninguém conferiu: só passa se a instalação declarar a faixa em `EGRESS_ALLOWED_CIDRS`.
- **Só conta o nome exato de quem administra:** na organização, na instalação ou numa liberação ao blueprint ou ao time. A lista do blueprint não conta, ou quem cuida dele faria de um curinga um nome exato.
- **As outras faixas reservadas** só passam declaradas.
- **O IPv4 dentro de um IPv6** (mapeado ou NAT64) segue a regra do IPv4. Os outros formatos que embutem um IPv4 são recusados.
- **A recusa tem causa própria**, e a tela não oferece pedir liberação, que não resolveria. Se só falta o nome completo, dá para pedi-lo ([ADR 0037](0037-rede-por-time.md)). O endereço só aparece nos registros do proxy.

## Alternativas consideradas

- **Conferir o nome antes e discar depois:** o DNS pode mudar entre as duas consultas.
- **Recusar toda faixa privada, com exceção declarada:** mais simples e mais fechado, mas pararia o git interno de quem atualiza.
- **Aceitar faixa privada também por curinga:** é o caso mais fácil de abusar. Basta controlar um subdomínio.
- **Deixar para a rede (firewall, NetworkPolicy):** no Docker não há uma, e cada instalação teria de lembrar.

## Consequências

- Um git interno liberado **só por curinga** (`.empresa.com`) para até alguém liberar o nome exato ou declarar a faixa. No chart, `egress.allowedCIDRs` já é essa declaração.
- Quem controla o DNS de um nome exato liberado ainda pode apontá-lo para uma faixa privada fora das redes do proxy. No Kubernetes, a NetworkPolicy barra; no Docker, o que protege é liberar só nomes de quem se confia.
- Um servidor na mesma rede do proxy, como um contêiner de git na rede do Compose, deixa de ser alcançado pelo nome liberado. O clone e o push do repositório da sandbox continuam, porque passam pela plataforma.
- A sandbox fica sabendo que um nome liberado leva para dentro, mas não para onde.
- Os webhooks usam as mesmas faixas (`internal/netguard`), com a regra deles: toda faixa interna precisa ser declarada ([ADR 0015](0015-webhooks-de-saida.md)).
