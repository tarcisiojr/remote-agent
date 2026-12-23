import { expect } from "@playwright/test";

import { askScm, fileIn } from "./scm.ts";
import type { Person } from "./test.ts";

interface Change {
  iid: number;
  branch: string;
  notes: { by: string; body: string }[];
  /** Do mais novo ao mais antigo, só os do branch. */
  commits: string[];
}

interface TaskFix {
  state: string;
  attempts: number;
  detail?: string;
}

/** Um job que falhou, com o log. reason é o motivo que o GitLab dá; sem ele, foi o script. */
export interface FailedJob {
  name: string;
  log: string;
  reason?: string;
}

/** O que o agente leu com a ferramenta da plataforma. */
interface Failure {
  attempt: number;
  limit: number;
  commit: string;
  warning: string;
  jobs: { name: string; log: string }[];
}

/** Um repositório por cenário: cada um recebe os webhooks do próprio gatilho. */
const PROJECTS = {
  gitlab: { url: "https://git.example.com", project: "acme/esteira" },
  github: { url: "https://github.example.com", project: "acme/oficina" },
  prints: { url: "https://git.example.com", project: "acme/vitrine" },
};

/** Um repositório com CI simulado (platform/pipelines.py) e a tarefa que abre um MR nele. */
export class PipelineRepo {
  private readonly project: string;
  private readonly owner: Person;
  private issue = 0;

  private constructor(owner: Person, project: string) {
    this.owner = owner;
    this.project = project;
  }

  static async create(
    owner: Person,
    kind: keyof typeof PROJECTS,
    options: object = {},
  ): Promise<PipelineRepo> {
    const { url, project } = PROJECTS[kind];
    const server = kind === "github" ? "github" : "gitlab";
    await owner.api.send("POST", "/api/v1/connections", {
      provider: server,
      baseUrl: url,
      token: "token-ana",
      repositories: { all: true, only: [] },
    });
    const trigger = await owner.api.send<{
      webhookUrl: string;
      secret: string;
    }>("POST", "/api/v1/triggers", {
      repoUrl: `${url}/${project}.git`,
      label: "agent",
      blueprint: "linux-claude",
      listen: "mention",
      ...options,
    });
    await askScm("quadros/gancho", {
      project,
      server,
      secret: trigger.secret,
      path: new URL(trigger.webhookUrl).pathname,
    });
    return new PipelineRepo(owner, project);
  }

  /** Abre a issue e pede ao agente um MR. */
  async start(title: string): Promise<Change> {
    const about = { project: this.project, by: "ana" };
    const { id: board } = await askScm<{ id: string }>("quadros/quadro", {
      ...about,
      name: title,
      columns: [],
    });
    const { iid } = await askScm<{ iid: number }>("quadros/issue", {
      ...about,
      board,
      title,
      body: "O total ignora o desconto.",
    });
    this.issue = iid;
    await askScm("quadros/comentar", {
      ...about,
      iid,
      text: `/agent comece. [eco: publicar agent/issue-${iid}]`,
    });
    await expect
      .poll(async () => (await this.change()).iid, {
        message: "o MR da tarefa",
        timeout: 120_000,
      })
      .toBeTruthy();
    return this.change();
  }

  /** Fala com o agente pela issue da tarefa. */
  async say(text: string) {
    await askScm("quadros/comentar", {
      project: this.project,
      by: "ana",
      iid: this.issue,
      text: `/agent ${text}`,
    });
  }

  /** A sandbox em que o agente trabalha. */
  async sandbox(): Promise<{ id: string; title: string }> {
    const { results } = await this.owner.api.send<{
      results: { issueIid: number; sandboxId: string }[];
    }>("GET", "/api/v1/tasks");
    const id = results.find((t) => t.issueIid === this.issue)!.sandboxId;
    return this.owner.api.send("GET", `/api/v1/sandboxes/${id}`);
  }

  change(): Promise<Change> {
    return askScm("pipelines/ver", {
      project: this.project,
      issue: this.issue,
    });
  }

  /** Termina o pipeline do último commit, ou do pedido, com estes jobs falhando. */
  async finish(jobs: FailedJob[], commit?: string) {
    const { iid } = await this.change();
    await askScm("pipelines/terminar", {
      project: this.project,
      iid,
      jobs,
      commit,
    });
  }

  /** Alguém muda a definição do pipeline no branch. */
  async changeDefinition() {
    const { iid } = await this.change();
    await askScm("pipelines/definicao", { project: this.project, iid });
  }

  async fix(): Promise<TaskFix | undefined> {
    const { results } = await this.owner.api.send<{
      results: { issueIid: number; fix?: TaskFix }[];
    }>("GET", "/api/v1/tasks");
    return results.find((t) => t.issueIid === this.issue)?.fix;
  }

  /**
   * Espera a plataforma chegar a este estado. A falha só vai ao agente depois de a
   * sessão ficar um minuto parada, porque o eco não diz se está livre.
   */
  async expectFix(want: Partial<Record<keyof TaskFix, unknown>>) {
    await expect
      .poll(() => this.fix(), {
        message: "o acompanhamento do CI",
        timeout: 240_000,
        intervals: [1000],
      })
      .toMatchObject(want);
  }

  /** Espera o agente enviar a correção e devolve o que ele leu da falha. */
  async corrected(before: Change): Promise<Failure> {
    const count = async () => (await this.change()).commits.length;
    await expect
      .poll(count, {
        message: "o commit da correção",
        timeout: 240_000,
        intervals: [1000],
      })
      .toBe(before.commits.length + 1);
    const answer = JSON.parse(
      await fileIn(this.project, before.branch, "falha.json"),
    );
    return answer.result.structuredContent;
  }
}
