# 01 — Visão geral

## Problema

Hoje o desenvolvedor precisa de uma máquina potente, com o ambiente de cada projeto configurado, para trabalhar com agentes de código. Isso limita onde e como ele trabalha, espalha código e credenciais por estações de trabalho e dificulta padronizar o uso dos agentes na empresa.

## Proposta

Uma plataforma web, rodando na rede interna da empresa, que:

1. **Provisiona ambientes remotos** (VMs ou pods) a partir de imagens pré-definidas (*blueprints*).
2. **Executa clients de agentes existentes** dentro desses ambientes. O primeiro é o Claude Code CLI; outros virão.
3. **Transmite as sessões para o navegador**: o dev abre, acompanha e opera várias sessões em paralelo de qualquer dispositivo (desktop é o principal).
4. **Integra com GitLab e GitHub**: o trabalho do agente vira MR/PR, revisado por humanos.
5. **Recebe eventos externos** (webhooks) que disparam tarefas para os agentes.
6. **Injeta contexto da empresa** no harness do client na hora de subir a sessão.

## Objetivos

- O dev não precisa de ambiente de desenvolvimento local.
- Abstração de client: adicionar um novo agente CLI não exige mudar o núcleo.
- Segurança como requisito central: a plataforma não pode virar porta de entrada para a rede da empresa.
- Ambientes reproduzíveis e rápidos de subir (blueprints versionados, warm pools).
- Suporte a Linux primeiro; Windows em seguida; macOS como possibilidade.
- Identidade visual customizável (temas instaláveis).

## Não-objetivos

- **Construir um harness de agente.** Usamos os clients oficiais, sem modificação.
- **Revender ou intermediar uso de LLM.** Cada usuário (ou a empresa, para os próprios funcionários) usa a própria licença ou credencial. Uma licença global pode ser avaliada no futuro.
- **Substituir o GitLab/GitHub como ferramenta de revisão.** A plataforma complementa o fluxo de MR, não o substitui.
- **Ser um produto SaaS multi-empresa** neste momento. O foco é a implantação interna.

## Requisitos

### Funcionais

| ID | Requisito |
|---|---|
| RF-01 | Iniciar, suspender, retomar e encerrar sessões de agente pela UI web |
| RF-02 | Várias sessões simultâneas por usuário |
| RF-03 | Terminal interativo e visão estruturada (timeline, diff) da sessão |
| RF-04 | Catálogo de blueprints de imagem (Linux, Windows, macOS) versionados |
| RF-05 | Gestão de secrets e variáveis de ambiente por escopo (org, time, projeto, usuário) |
| RF-06 | Webhooks de entrada e regras que disparam tarefas |
| RF-07 | Conectores GitLab e GitHub: clone, branch, MR/PR, comentários, review |
| RF-08 | Suporte a vários clients de agente via adaptadores |
| RF-09 | Injeção de contexto da plataforma (instruções, MCP, políticas) no client |
| RF-10 | Instalação de temas visuais pela administração |
| RF-11 | Workspace persistente entre sessões |
| RF-12 | (Futuro) Acesso ao workspace pela IDE local via túnel autenticado |

### Não funcionais

| ID | Requisito |
|---|---|
| RNF-01 | Isolamento forte entre sessões e entre a sessão e a rede corporativa |
| RNF-02 | Nenhuma porta de entrada aberta nos ambientes de execução |
| RNF-03 | Auditoria completa: quem fez o quê, quando, em qual sessão |
| RNF-04 | SSO corporativo com MFA e RBAC |
| RNF-05 | Sessão pronta em segundos quando houver warm pool |
| RNF-06 | Nenhum trabalho perdido ao suspender ou destruir um ambiente |
| RNF-07 | Interface acessível (WCAG 2.1 AA) e responsiva |

## Diagrama de contexto

```mermaid
flowchart LR
    dev([Desenvolvedor<br/>navegador])
    admin([Administrador])
    plat[Remote Agents]
    sso[SSO corporativo<br/>Keycloak / AD]
    scm[GitLab / GitHub]
    llm[Provedores de LLM<br/>Anthropic, Bedrock, Vertex...]
    pkg[Mirror de pacotes<br/>Nexus / Artifactory]
    siem[SIEM]

    dev -->|opera sessões, revisa trabalho| plat
    admin -->|blueprints, secrets, temas, regras| plat
    plat -->|autenticação OIDC| sso
    scm -->|webhooks| plat
    plat -->|clone, MR, comentários| scm
    plat -->|inferência, via egress proxy| llm
    plat -->|dependências| pkg
    plat -->|logs de auditoria| siem
```

## Glossário

| Termo | Significado |
|---|---|
| **Client** | O CLI do agente (ex.: Claude Code). A plataforma não o modifica |
| **Adaptador** | Código da plataforma que sabe instalar, iniciar e ler eventos de um client |
| **Blueprint** | Definição versionada de um ambiente: SO, imagem, ferramentas, clients, recursos, rede |
| **Workspace** | Ambiente persistente de um usuário (volume de código + home), criado a partir de um blueprint |
| **Sandbox** | Instância em execução (pod com Kata, VM) que hospeda um workspace |
| **Sessão** | Uma execução de um client numa sandbox, interativa ou em modo tarefa |
| **`agentd`** | Daemon da plataforma dentro da sandbox; ponte entre o client e o control plane |
| **Relay** | Gateway que recebe as conexões de saída dos `agentd` e as liga à UI |
| **Contexto** | Instruções, MCP servers, políticas e skills que a plataforma entrega ao client |
