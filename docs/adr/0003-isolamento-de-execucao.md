# 0003 — Isolamento de execução por SO

- **Status:** Proposto
- **Data:** 2026-12-19

## Contexto

As sandboxes executam código e comandos decididos por um agente que lê conteúdo não confiável. Containers comuns compartilham o kernel do host.

## Decisão

- **Linux:** Kubernetes com `kubernetes-sigs/agent-sandbox` e RuntimeClass **Kata Containers** (isolamento de VM).
- **Windows:** **KubeVirt**.
- **macOS:** **Tart + Orchard** em hosts Apple Silicon.
- Execução num **cluster e VLAN dedicados**, separados do control plane, com NetworkPolicy default-deny e saída apenas pelo Egress Proxy.

## Alternativas consideradas

- **Containers comuns (runc):** isolamento insuficiente para código não confiável.
- **gVisor:** isolamento bom e sem exigir virtualização nos nós; fica como plano B para o piloto se os nós não suportarem Kata.
- **VMs de nuvem pública:** possível via outro `ComputeProvider`, mas a implantação é interna.

## Consequências

- Nós do cluster de execução precisam de suporte a virtualização.
- Três mecanismos diferentes para operar; mitigado pela interface `ComputeProvider`.
- Tart/Orchard: licença Fair Source e EULA da Apple precisam ser validadas antes do uso.
