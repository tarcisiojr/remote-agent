"""O CI simulado dos dois servidores: os pipelines do GitLab e o GitHub Actions dos
MRs e PRs que as tarefas abrem, com o log de cada job, e os webhooks de quando um
pipeline termina. As issues e os MRs e PRs são os de quadros.py.

O cenário decide o resultado por /pipelines/<ação>. Como no GitHub de verdade, o log
fica em outro servidor, e ele recusa o pedido que leve a credencial do primeiro.
"""
import re
import subprocess
from urllib.parse import parse_qs, unquote

import quadros

# Um repositório por cenário: um só dono recebe os webhooks de cada um.
REPOS = ("acme/esteira", "acme/oficina", "acme/vitrine")
DEFINITION = {"acme/esteira": ".gitlab-ci.yml", "acme/oficina": ".github/workflows/ci.yml"}
# A pipeline de cada commit, e os jobs pelo número.
runs, jobs = {}, {}


def git(project, *args):
    """Roda no repositório publicado. Devolve None se o git recusar."""
    done = subprocess.run(["git", "-C", f"/repos/{project}.git", *args], capture_output=True, text=True)
    return done.stdout.strip() if done.returncode == 0 else None


def head(change):
    return git(change["project"], "rev-parse", f"refs/heads/{change['branch']}")


# ---------------------------------------------------------------- o cenário

def finish(data):
    """Termina o pipeline de um commit, o último se nenhum é dito, e avisa por webhook."""
    project = data["project"]
    change = quadros.changes[project, data["iid"]]
    commit, failed, number = data.get("commit") or head(change), [], quadros.number()
    for job in data["jobs"]:
        made = {"id": quadros.number(), "project": project, **job}
        jobs[made["id"]] = made
        failed.append(made)
    runs[project, commit] = {"id": number, "commit": commit, "branch": change["branch"], "jobs": failed}
    if quadros.is_github(project):
        quadros.github_event(project, "workflow_run", "completed", "ana", workflow_run=workflow_run(project, runs[project, commit]))
    else:
        quadros.emit(project, "Pipeline Hook", {
            "object_kind": "pipeline", "user": quadros.gitlab_user("ana"), "project": {"path_with_namespace": project},
            "object_attributes": {"id": number, "sha": commit, "ref": change["branch"], "status": status(runs[project, commit])},
        })
    return {}


def change_definition(data):
    """Alguém muda a definição do pipeline no branch do MR."""
    project = data["project"]
    change, work, path = quadros.changes[project, data["iid"]], f"/tmp/mudanca-{quadros.number()}", DEFINITION[project]
    run = lambda *args: subprocess.run(args, check=True, capture_output=True)
    run("git", "clone", "-q", "-b", change["branch"], f"/repos/{project}.git", work)
    run("sh", "-c", 'mkdir -p "$(dirname "$1")" && echo "teste: $2" > "$1"', "sh", f"{work}/{path}", str(quadros.number()))
    run("git", "-C", work, "add", ".")
    run("git", "-C", work, "-c", "user.name=Bia", "-c", "user.email=bia@example.com", "commit", "-qm", "ci: trocar o teste")
    run("git", "-C", work, "push", "-q", "origin", change["branch"])
    return {}


def see(data):
    """O MR ou PR da issue, com os comentários e o último commit; nada, se ainda não há."""
    project = data["project"]
    branch = f"agent/issue-{data['issue']}"
    for change in quadros.changes.values():
        if change["project"] == project and change["branch"] == branch:
            log = git(project, "log", "--format=%H", f"main..{branch}")
            return {**change, "commits": log.split()}
    return {}


ACTIONS = {"terminar": finish, "definicao": change_definition, "ver": see}


def act(name, data):
    with quadros.lock:
        return ACTIONS[name](data)


# ---------------------------------------------------------------- GitLab

def status(run):
    return "failed" if run["jobs"] else "success"


def gitlab(method, path, query, data, by):
    """Responde (código, corpo), ou None se o pedido é de quadros.py."""
    if method == "GET" and unquote(path).removeprefix("/projects/") in REPOS:
        return 200, {"default_branch": "main", "visibility": "public"}
    found = re.fullmatch(r"/projects/([^/]+)/(.+)", path)
    if method != "GET" or not found or unquote(found[1]) not in REPOS:
        return None
    project, rest, given = unquote(found[1]), found[2], parse_qs(query)
    if rest == "merge_requests":
        opened = [c for (repo, _), c in quadros.changes.items() if repo == project and c["branch"] == given["source_branch"][0]]
        return 200, [merge_request(c) for c in opened]
    if found := re.fullmatch(r"merge_requests/(\d+)", rest):
        change = quadros.changes.get((project, int(found[1])))
        return change and (200, merge_request(change))
    if found := re.fullmatch(r"pipelines/(\d+)/jobs", rest):
        run = next(r for r in runs.values() if r["id"] == int(found[1]))
        return 200, [{
            "id": j["id"], "name": j["name"], "web_url": f"{quadros.GITLAB}/{project}/-/jobs/{j['id']}", "allow_failure": False,
            "failure_reason": j.get("reason", "script_failure"),
        } for j in run["jobs"]]
    if found := re.fullmatch(r"jobs/(\d+)/trace", rest):
        return 200, jobs[int(found[1])]["log"].encode()
    if found := re.fullmatch(r"repository/files/([^/]+)", rest):
        blob = git(project, "rev-parse", f"{given['ref'][0]}:{unquote(found[1])}")
        return (200, {"blob_id": blob}) if blob else (404, {})
    return (200, []) if rest == "repository/tree" else None


def merge_request(change):
    project, tip = change["project"], head(change)
    base = git(project, "merge-base", "main", tip)
    # Até o pipeline do último commit começar, o MR ainda mostra o anterior.
    recent = [runs[project, c] for c in git(project, "log", "--format=%H", tip).split() if (project, c) in runs]
    return {
        "iid": change["iid"], "title": "Corrige o total", "web_url": change["url"], "state": "opened", "draft": False, "sha": tip,
        "source_branch": change["branch"], "target_branch": "main", "source_project_id": 1, "target_project_id": 1,
        "author": {"username": change["author"]}, "diff_refs": {"base_sha": base, "start_sha": base, "head_sha": tip},
        "head_pipeline": {"id": recent[0]["id"], "sha": recent[0]["commit"], "ref": change["branch"], "status": status(recent[0])} if recent else None,
    }


# ---------------------------------------------------------------- GitHub

def workflow_run(project, run):
    return {
        "id": run["id"], "workflow_id": 1, "event": "pull_request", "head_branch": run["branch"], "head_sha": run["commit"], "status": "completed",
        "conclusion": "failure" if run["jobs"] else "success", "head_repository": {"full_name": project},
    }


def github(method, path, query, data, by):
    """Responde (código, corpo), ou None se o pedido é de quadros.py."""
    found = re.fullmatch(r"/repos/([^/]+/[^/]+)/(.+)", path)
    if method != "GET" or not found or found[1] not in REPOS:
        return None
    project, rest, given = found[1], found[2], parse_qs(query)
    if found := re.fullmatch(r"pulls/(\d+)", rest):
        change = quadros.changes.get((project, int(found[1])))
        return change and (200, pull(change))
    if rest == "actions/runs":
        run = runs.get((project, given["head_sha"][0]))
        return 200, {"workflow_runs": [workflow_run(project, run)] if run else []}
    if found := re.fullmatch(r"actions/runs/(\d+)/jobs", rest):
        run = next(r for r in runs.values() if r["id"] == int(found[1]))
        return 200, {"jobs": [{
            "id": j["id"], "name": j["name"], "html_url": f"{quadros.GITHUB}/{project}/actions/runs/{run['id']}/job/{j['id']}", "conclusion": "failure",
            "steps": [{"name": "Set up job", "conclusion": "success"}, {"name": "Testar", "conclusion": "failure"}],
        } for j in run["jobs"]]}
    if found := re.fullmatch(r"actions/jobs/(\d+)/logs", rest):
        return 302, {}, [("Location", f"{quadros.GITLAB}/logs/{found[1]}")]
    if rest == "contents/.github":
        tree = git(project, "rev-parse", f"{given['ref'][0]}:.github/workflows")
        return (200, [{"name": "workflows", "sha": tree}]) if tree else (404, {})
    return None


def pull(change):
    project = change["project"]
    return {
        "number": change["iid"], "title": "Corrige o total", "html_url": change["url"], "state": "open", "draft": False, "merged": False,
        "user": {"login": change["author"]}, "base": {"ref": "main", "sha": git(project, "rev-parse", "main")},
        "head": {"ref": change["branch"], "sha": head(change), "repo": {"full_name": project}},
    }


def stored_log(path, headers):
    """O servidor que guarda os logs do GitHub: o link basta, e uma credencial é um erro."""
    if headers.get("Authorization"):
        return 400, {"message": "a credencial do GitHub não deveria vir aqui"}
    return 200, jobs[int(path.rpartition("/")[2])]["log"].encode()
