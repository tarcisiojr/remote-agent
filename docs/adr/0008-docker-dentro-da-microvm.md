# 0008 — Docker da sandbox dentro da microVM dela

- **Status:** Aceito
- **Data:** 2026-12-20

## Contexto

A plataforma precisa servir para qualquer tipo de solução, e testar de ponta a ponta costuma exigir subir uma stack com Docker. Dar Docker ao agente equivale a dar root na máquina onde o Docker roda. Isso não pode alcançar o host, outra sandbox ou a rede interna.

## Decisão

- Cada sandbox roda numa **microVM própria (Kata Containers)**. O blueprint que pede a feature oficial `docker-in-docker` ganha um `dockerd` ao lado do agente, **na mesma microVM**. O agente continua sem root e só recebe o soquete.
- Sem RuntimeClass de microVM, a plataforma recusa o recurso. O ambiente local com Docker também recusa.
- Uma `ValidatingAdmissionPolicy` do chart é a trava: no namespace das sandboxes, só o contêiner `dockerd` com a imagem da plataforma pode ser privilegiado, e sempre na microVM.
- **Assumimos que o agente vira root na microVM.** A rede é controlada por fora dela, por um CNI que descarta origem forjada.

## Alternativas consideradas

- **Soquete do Docker do host ou contêiner privilegiado comum:** dão root no host.
- **Sysbox:** não usa contêiner privilegiado, mas divide o kernel com o host.
- **gVisor:** limitações de rede para Docker interno.

## Consequências

- Os nós precisam de virtualização e o cluster, de Kubernetes 1.32 ou mais novo.
- O namespace das sandboxes deixa o perfil `restricted` do Pod Security quando o recurso está ligado: a política de admissão passa a ser obrigatória.
- **NetworkPolicy não basta.** Com a rede padrão do k3s, root na microVM se passou pelo proxy e pelo control plane por ARP, e alcançou o host por IPv6. O CNI precisa isolar cada pod (testado com Calico), e o IPv6 dos pods precisa ser filtrado.
- A memória da sandbox é dividida ao meio entre o agente e o Docker.
