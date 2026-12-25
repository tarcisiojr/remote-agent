#!/usr/bin/env python3
"""Procura o CI completo que já aprovou exatamente este commit (ADR 0056).

Escreve run=NÚMERO, ou run= quando os testes precisam rodar. Na dúvida, precisam:
uma falha daqui nunca aprova, e também não impede a versão de sair.

Só o número da execução, conferido, sai do que a API responde. O resto do texto dela
não vai à saída, ao resumo nem a um comando.
"""
import json
import os
import pathlib
import re
import subprocess
import sys
import urllib.request

ROOT = pathlib.Path(__file__).resolve().parents[2]
WORKFLOW = ".github/workflows/ci.yml"
# Todos os jobs de um CI completo. Quando "nada mudou" no chart, os do cluster
# dão lugar a um só, pulado, e a execução não serve. O teste cobra a lista dos workflows.
JOBS = {
    "Dependências e workflows", "O que mudou", "Go", "Web",
    "E2E (geral)", "E2E (plataforma)", "E2E (editor)", "E2E (backup)",
    "Kubernetes / Chart", "Kubernetes / Atualização", "Kubernetes / Assinatura",
    "Kubernetes / Reserva (controlplane)", "Kubernetes / Reserva (relay)",
}
# Uma resposta fora do formato também é "não deu para conferir".
UNREADABLE = (OSError, ValueError, KeyError, TypeError, AttributeError)


def get(path):
    """Lê um endereço da API deste repositório."""
    api = os.environ.get("GITHUB_API_URL", "https://api.github.com")
    request = urllib.request.Request(f"{api}/repos/{os.environ['GITHUB_REPOSITORY']}/actions/{path}", headers={
        "Authorization": f"Bearer {os.environ['GH_TOKEN']}", "Accept": "application/vnd.github+json"})
    with urllib.request.urlopen(request, timeout=20) as response:
        return json.load(response)


def eligible(run, repository, sha):
    """Um push neste repositório, com este commit, pelo arquivo do CI. Um PR testa outra coisa:
    a junção dele com a main, e pode vir de um fork."""
    return (run["path"].partition("@")[0] == WORKFLOW and run["event"] == "push" and run["head_sha"] == sha
            and run["repository"]["full_name"] == run["head_repository"]["full_name"] == repository
            and run["status"] == "completed" and run["conclusion"] == "success"
            and type(run["id"]) is int and run["id"] > 0)


def missing(answer):
    """O que falta para os jobs serem os de um CI completo, todos com sucesso."""
    jobs = answer["jobs"]
    passed = [j["name"] for j in jobs if j["status"] == "completed" and j["conclusion"] == "success"]
    if len(jobs) == answer["total_count"] == len(passed) and sorted(passed) == sorted(JOBS):
        return []
    return sorted(JOBS - set(passed)) or ["há um job a mais, repetido ou sem sucesso"]


def approved_run(repository, sha, get=get):
    """Devolve (número da execução ou None, motivo)."""
    if not re.fullmatch(r"[0-9a-f]{40}", sha):
        return None, "o commit não foi reconhecido"
    file = pathlib.PurePosixPath(WORKFLOW).name
    reason = "nenhuma execução do CI aprovou este commit"
    runs = get(f"workflows/{file}/runs?head_sha={sha}&event=push&status=success&per_page=20")["workflow_runs"]
    for run in runs:
        if not eligible(run, repository, sha):
            continue
        absent = missing(get(f"runs/{run['id']}/jobs?filter=latest&per_page=100"))
        if not absent:
            return run["id"], ""
        reason = f"a execução {run['id']} não serve; faltou: {', '.join(absent)}"
    return None, reason


def main():
    try:
        sha = subprocess.run(["git", "rev-parse", "HEAD"], cwd=ROOT, capture_output=True, text=True, check=True).stdout.strip()
        run, reason = approved_run(os.environ["GITHUB_REPOSITORY"], sha)
    except (*UNREADABLE, subprocess.SubprocessError) as e:
        run, reason = None, f"não deu para conferir ({type(e).__name__})"
    if run:
        server = os.environ.get("GITHUB_SERVER_URL", "https://github.com")
        text = f"Testes aproveitados da [execução {run}]({server}/{os.environ['GITHUB_REPOSITORY']}/actions/runs/{run}), que aprovou o commit `{sha}`."
    else:
        text = f"Os testes rodam nesta execução: {reason}."
    print(text, file=sys.stderr)
    if summary := os.environ.get("GITHUB_STEP_SUMMARY"):
        with open(summary, "a", encoding="utf-8") as file:
            file.write(text + "\n")
    print(f"run={run or ''}")


if __name__ == "__main__":
    main()
