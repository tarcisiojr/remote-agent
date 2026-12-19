# 0002 — `agentd` com conexão apenas de saída via Relay

- **Status:** Proposto
- **Data:** 2026-12-19

## Contexto

A UI precisa de terminal, eventos e chamadas MCP das sandboxes em tempo real. Abrir portas de entrada nas sandboxes aumenta a superfície de ataque e complica a rede.

## Decisão

Cada sandbox roda um daemon próprio, o `agentd` (Go, binário único para Linux, Windows e macOS), que **abre uma conexão de saída** com mTLS para o **Relay Gateway**. O Relay multiplexa PTY, eventos e MCP entre a UI e a sandbox. O control plane nunca conecta para dentro da sandbox.

Bootstrap com token de uso único injetado na criação; certificado mTLS de curta duração emitido em seguida.

## Alternativas consideradas

- **SSH direto nas sandboxes:** exige porta de entrada, gestão de chaves e não entrega eventos estruturados.
- **`kubectl exec`/API do Kubernetes:** não funciona igual para VMs Windows e macOS e dá à UI acesso demais ao cluster.
- **AgentAPI do Coder:** boa referência, mas focada em controle HTTP local; ainda precisaríamos do túnel e da multiplexação.

## Consequências

- Nenhuma porta de entrada nas sandboxes; a rede de execução fica simples de restringir.
- O Relay vira componente crítico: precisa escalar horizontalmente e ser monitorado.
- O `agentd` é a peça que precisa funcionar em três SOs.
