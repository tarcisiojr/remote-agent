<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-dark.svg">
    <img src="docs/assets/logo-light.svg" alt="Remote Agents" height="48">
  </picture>
</h1>

**English** · [Português (Brasil)](README.pt-BR.md)

Run coding agents in isolated remote environments and operate them from the browser. Remote Agents is a self-hosted platform, starting with the Claude Code CLI, for teams that want to work with agents without a development environment on each person's machine.

> **Status:** the MVP works in the local environment, along with part of the next phase (autonomous agents and themes). **It is not ready for production yet**: see [what is missing](docs/architecture/09-roadmap.md#situação-atual).

[Features](#features) · [How it works](#how-it-works) · [Getting started](#getting-started) · [Security](#security) · [Contributing](#contributing) · [Documentation](#documentation) · [License](#license)

## Features

- **On-demand sandboxes.** Create, suspend, resume and delete environments from blueprints. The workspace persists, and each user logs in to Claude Code only once.
- **Saved blueprints.** Turn the workspace of a configured sandbox into a starting point for the team, without credentials.
- **Several sessions per sandbox.** Status overview with previews, full terminal, attachments (paste, drag or button) and keyboard shortcuts. Closing the browser does not stop the agent.
- **GitLab and GitHub**, including self-hosted instances. Agents clone, push and open draft merge or pull requests with the user's account, and the token never enters the sandbox.
- **Autonomous agents.** Label an issue and an agent implements it and opens the merge request. Comments on the issue or on the merge request continue the work. Grafana, Datadog and any tool with webhooks can also start tasks.
- **Flexible login.** Single sign-on (OIDC), email and password, Google or other providers, configured by the administrator, with `admin` and `dev` roles.
- **Port preview.** Open in the browser the app the agent started in a sandbox, at its own address per sandbox and port. Several people can run the same project without port clashes.
- **Right-sized sandboxes.** The agent knows its memory, CPUs, disk and Docker, checks them against the repository's `devcontainer.json` and moves itself to a bigger sandbox when needed, keeping the workspace and the conversation.
- **Company themes.** Install them at runtime, with AA contrast checked.

## How it works

```mermaid
flowchart LR
    browser([Browser])
    scm[GitLab / GitHub]
    net[Allowed domains<br/>LLM APIs, package registries]

    subgraph platform[Platform]
        cp[Control plane]
        relay[Relay]
        egress[Egress proxy]
        data[(Postgres · OpenBao)]
    end

    subgraph sandbox[Sandbox]
        agentd[agentd]
        agent[Claude Code in tmux]
    end

    browser <-->|UI, terminal| cp
    cp <--> relay
    cp --- data
    agentd ==>|outbound connection| relay
    agentd --- agent
    agent -->|all external traffic| egress --> net
    scm -->|webhooks| cp
    cp -->|git, merge requests| scm
```

1. You create a sandbox from a **blueprint**, optionally with a repository. The **control plane** starts it on Docker (local) or Kubernetes.
2. **`agentd`**, the daemon inside the sandbox, connects out to the **Relay**. The sandbox opens no inbound ports.
3. Each session is the agent itself running in `tmux`, streamed to your browser. It keeps working when you disconnect.
4. Git operations on the sandbox's repository go through the platform, which adds your credential outside the sandbox.
5. The result becomes a **draft** merge or pull request for a person to review.

For autonomous tasks, a webhook replaces step 1, and review comments go back to the same session.

## Getting started

### Try the interface

This uses demo data and needs only Node.js 22.12+ and [pnpm](https://pnpm.io):

```bash
pnpm --dir web install
make web-demo     # http://localhost:5173
```

### Run the whole platform

You need Docker, Node.js 22.12+ and pnpm. The [local environment guide](docs/development/ambiente-local.md) was written for macOS with Docker Desktop and covers the recommended resources (6 CPUs, 12 GB of memory).

```bash
pnpm --dir web install
make up           # generates local secrets, builds the images and starts the services
make web-dev      # http://localhost:5173
```

If port 5173 is taken, set `WEB_PORT` for both commands. Behind a corporate proxy that inspects TLS, put the company CA in `deploy/certs/` before `make up`. Colima works in place of Docker Desktop; rootless Podman does not. The guide has the details.

Sign in with `admin` / `admin` or `dev` / `dev`. Then connect your GitLab or GitHub account in the settings, create a sandbox and log in to Claude Code in the session, with your own account or API key.

> The local environment uses ordinary containers and gives the control plane access to the Docker socket. Do not use sensitive repositories or credentials in it.

| Command | What it does |
|---|---|
| `make logs` | Follows the service logs |
| `make down` | Stops the platform and keeps the volumes |
| `make sandboxes-rm` | Removes the sandbox containers |
| `make help` | Lists all commands |

### Deploy to Kubernetes

Each release publishes a Helm chart and multi-architecture images, signed and with an SBOM; the [releases guide](docs/operations/versoes.md) covers installing, verifying, upgrading and rolling back. Agent images such as Claude Code's are never published; you build your own. Read the [deployment guide](docs/architecture/08-implantacao.md#instalação-com-helm) first: it lists the prerequisites and the cluster settings that isolation depends on, such as Kata Containers and the network plugin.

## Security

Agents read untrusted content and run commands, so the platform assumes an agent can be manipulated and limits what it can reach:

- **Network:** sandboxes have no direct route out. External traffic goes through a proxy with a domain allowlist.
- **Isolation:** on Kubernetes, sandboxes can run in microVMs with Kata Containers. Without a microVM runtime, they share the node's kernel.
- **Secrets:** stored in OpenBao. Git tokens stay outside the sandbox, but the environment variables you define are visible inside it.
- **Review and audit:** agents open merge requests as drafts, and the platform records relevant actions.

Some risks remain open, such as data leaving through allowed domains that accept uploads. The [security document](docs/architecture/04-seguranca.md) describes the threat model, the controls and the known limits.

## Contributing

Issues and pull requests are welcome. For larger changes, open an issue first to agree on the approach.

1. Create a branch from `main`; do not push directly to it.
2. Make the change, with tests for new behavior.
3. Run the checks for what you changed:

   | Command | What it checks |
   |---|---|
   | `make go-check` | Go formatting, vet, tests with the race detector and the 95% coverage floor (needs Go, version in [`go.mod`](go.mod), and a C compiler) |
   | `make web-check` | Frontend lint, types, tests with coverage and build |
   | `make check` | Both of the above |
   | `make e2e` | The whole platform end to end, in a disposable copy with a real browser (needs Docker, Go, Node.js 22.18+ and pnpm) |
   | `make backup-check` | Backup of one disposable platform restored into another, plus the failure cases (same needs as `make e2e`) |
   | `make kube-check` | The Helm chart, in a disposable kind cluster |
   | `make kube-upgrade-check` | The upgrade from the last published version, in a disposable kind cluster |
   | `make kube-standby-check` | The standby control plane and Relay taking over, in a disposable two-node kind cluster |
   | `make migrations-check` | That no database migration already in `main` changed (needs Python 3) |
   | `make vm-check` | The test VM scripts, with simulated commands |
   | `make deps-check` | Known vulnerabilities with a fix in the Go and web dependencies (needs Docker) |
   | `make workflows-check` | The GitHub workflows (needs Docker) |
   | `make release-check` | A rehearsal of a release, without publishing (needs Docker with buildx, Helm, oras and Python 3.11+) |

   With the platform running (`make up`), `make go-check` also tests against the local Postgres.
4. If users will notice the change, add it to `Não lançado` in the [CHANGELOG](CHANGELOG.md).
5. Commit in small steps, following the style of the history: `type(scope): description`, for example `feat(ui): …` or `fix(sandbox): …`.
6. Open a pull request explaining what changed and why.

Code comments, commit messages and the detailed documentation are in Brazilian Portuguese. When you change this README, update [README.pt-BR.md](README.pt-BR.md) too. Record architecture decisions as ADRs, using the [template](docs/adr/template.md), and read [DESIGN.md](DESIGN.md) before changing the interface.

Never commit secrets. Local ones live in `deploy/compose/.env`, which Git ignores.

### Project structure

```
cmd/            executables (controlplane, relay, agentd, egress)
internal/       control plane, Relay, agentd, egress proxy and protocol
web/            interface (Vite + React + shadcn/ui)
deploy/         images, blueprints, Docker Compose, Helm chart and test VM
docs/           architecture, ADRs and guides
PRODUCT.md      product context
DESIGN.md       visual system
```

## Documentation

These documents are in Portuguese. The architecture documents describe the target design; the roadmap shows what is already implemented.

- [Overview and glossary](docs/architecture/01-visao-geral.md)
- [Components](docs/architecture/02-componentes.md) and [flows](docs/architecture/03-fluxos.md)
- [Security](docs/architecture/04-seguranca.md)
- [Blueprints](docs/architecture/06-blueprints.md)
- [Deployment](docs/architecture/08-implantacao.md)
- [Releases: install, verify, upgrade](docs/operations/versoes.md) and [changelog](CHANGELOG.md)
- [Roadmap and current status](docs/architecture/09-roadmap.md)
- [Local environment, GitLab, GitHub and automation](docs/development/ambiente-local.md)
- [Full index, with the ADRs](docs/README.md)

## License

Remote Agents is licensed under the [Apache License 2.0](LICENSE). Unless you state otherwise, contributions you submit to the project are under the same license.

The license covers this repository's code. Claude Code and the other third-party tools it uses have their own terms.
