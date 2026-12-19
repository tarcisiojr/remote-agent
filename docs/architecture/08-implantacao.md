# 08 — Implantação

## Topologia

```mermaid
flowchart TB
    subgraph DC[Datacenter / nuvem privada da empresa]
        subgraph C1[Cluster control]
            cp[Control plane<br/>serviços Go + Web UI]
            pg[(CloudNativePG)]
            nats[(NATS JetStream)]
            bao[(OpenBao)]
            harbor[(Harbor)]
            minio[(MinIO)]
            kc[Keycloak<br/>ou SSO existente]
        end
        subgraph C2[Cluster exec — VLAN isolada]
            kata[Nós Linux<br/>RuntimeClass Kata]
            kv[Nós KubeVirt<br/>Windows]
            as[agent-sandbox controller]
        end
        subgraph MAC[Hosts Apple Silicon]
            orch[Orchard workers]
        end
        egress[Egress Proxy<br/>Envoy ou Squid]
    end
    C2 --> egress
    MAC --> egress
    C2 -->|mTLS| cp
    MAC -->|mTLS| cp
```

## Componentes de infraestrutura

| Função | Escolha |
|---|---|
| Orquestração | Kubernetes (dois clusters: `control` e `exec`) |
| Sandboxes Linux | `kubernetes-sigs/agent-sandbox` + Kata Containers |
| VMs Windows | KubeVirt |
| VMs macOS | Tart + Orchard 🔬 (licença Fair Source; EULA da Apple exige hardware Apple) |
| Rede | Cilium (NetworkPolicy default-deny, observabilidade de fluxos) |
| Egress | Envoy ou Squid com allowlist e Credential Injector 🔬 |
| Banco | Postgres via CloudNativePG |
| Mensageria | NATS JetStream |
| Secrets | OpenBao (fork aberto do Vault) |
| Registry | Harbor (com scan e verificação de assinatura) |
| Objetos | MinIO |
| Identidade | Keycloak ou o IdP corporativo existente (OIDC) |
| Entrega | GitOps com Argo CD + Helm charts |
| Observabilidade | OpenTelemetry, Prometheus, Loki, Grafana; exportação de auditoria para o SIEM |
| Admissão | Política que só aceita imagens assinadas (Kyverno ou similar) |

## Por que dois clusters

- O cluster `exec` roda código não confiável. Separá-lo do `control` limita o estrago de uma fuga de sandbox.
- Permite políticas de rede, nós e atualizações diferentes para cada um.
- O `control` não precisa de nós com virtualização aninhada.

Para um ambiente de desenvolvimento ou prova de conceito, um único cluster com namespaces separados é aceitável.

## Requisitos de nós

- Nós do `exec` com suporte a virtualização (bare metal ou VMs com nested virtualization) para Kata e KubeVirt.
- Armazenamento com suporte a snapshot de PVC (CSI) para suspender e retomar workspaces.

## Escala e disponibilidade

- Serviços do control plane sem estado, com réplicas atrás do gateway.
- Relay horizontal: o roteamento sessão → instância do Relay fica no NATS.
- Postgres com réplica e backup contínuo (CloudNativePG).
- Capacidade do `exec` controlada por quotas por time e tamanho dos warm pools.
