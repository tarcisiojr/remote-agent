"""Os quadros simulados do GitLab e do GitHub: a parte das duas APIs com que a
plataforma acompanha os cartões, e os webhooks que cada servidor manda.

O que as pessoas fazem chega por /quadros/<ação>, com quem fez em "por". Como nos
servidores de verdade, tudo que muda uma issue gera o mesmo webhook, tenha sido
uma pessoa ou a própria plataforma; no GitHub, mover um cartão não gera nenhum.
"""
import hashlib
import hmac
import json
import queue
import re
import threading
import time
import urllib.request
from urllib.parse import parse_qs, unquote

GITLAB, GITHUB = "https://git.example.com", "https://github.example.com"
STATUS = "Status"
people = {"ana": 7, "bia": 8}  # o GitLab identifica quem escreveu só pelo número
lock = threading.RLock()
boards, issues, changes, hooks = {}, {}, {}, {}
events = queue.Queue()
next_number = 100


def number():
    global next_number
    next_number += 1
    return next_number


def now():
    return time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())


def is_github(project):
    return hooks.get(project, {}).get("server") == "github"


# ---------------------------------------------------------------- webhooks

def emit(project, event, payload):
    if project in hooks:
        events.put((project, event, json.dumps(payload).encode()))


def deliver():
    """Entrega um de cada vez, na ordem em que aconteceram."""
    while True:
        project, event, body = events.get()
        hook = hooks[project]
        headers = {"Content-Type": "application/json"}
        if is_github(project):
            signature = hmac.new(hook["secret"].encode(), body, hashlib.sha256).hexdigest()
            headers |= {"X-GitHub-Event": event, "X-Hub-Signature-256": f"sha256={signature}"}
        else:
            headers |= {"X-Gitlab-Token": hook["secret"], "X-Gitlab-Event": event}
        request = urllib.request.Request("http://web:8080" + hook["path"], body, headers)
        try:
            urllib.request.build_opener(urllib.request.ProxyHandler({})).open(request, timeout=20).read()
        except Exception as err:  # o cenário vê o efeito que faltou
            print("webhook recusado:", event, err, flush=True)
        hook["last"] = (project, event, body)
        events.task_done()


threading.Thread(target=deliver, daemon=True).start()


def gitlab_user(by):
    return {"id": people.get(by, 99), "username": by}


def gitlab_issue(issue):
    return {
        "iid": issue["iid"], "author_id": people.get(issue["author"], 99), "title": issue["title"],
        "description": issue["body"], "url": issue_url(issue),
    }


def issue_url(issue):
    if is_github(issue["project"]):
        return f"{GITHUB}/{issue['project']}/issues/{issue['iid']}"
    return f"{GITLAB}/{issue['project']}/-/issues/{issue['iid']}"


def github_issue(issue):
    return {
        "number": issue["iid"], "title": issue["title"], "body": issue["body"], "html_url": issue_url(issue),
        "state": issue["state"], "closed_at": issue["closed_at"], "user": {"login": issue["author"]}, "labels": [], "comments": len(issue["notes"]),
    }


def github_event(project, event, action, by, **more):
    emit(project, event, {"action": action, "repository": {"full_name": project}, "sender": {"login": by}, **more})


def issue_changed(issue, by, action, before):
    if is_github(issue["project"]):
        github_event(issue["project"], "issues", {"close": "closed", "reopen": "reopened"}.get(action, "edited"), by, issue=github_issue(issue))
        return
    titles = lambda labels: [{"title": name} for name in labels]
    emit(issue["project"], "Issue Hook", {
        "object_kind": "issue", "user": gitlab_user(by), "project": {"path_with_namespace": issue["project"]},
        "object_attributes": gitlab_issue(issue) | {"action": action}, "labels": titles(issue["labels"]),
        "changes": {"labels": {"previous": titles(before), "current": titles(issue["labels"])}} if before != issue["labels"] else {},
    })


# ---------------------------------------------------------------- o que muda

def column(board, issue):
    """O nome da coluna em que a issue está."""
    if is_github(issue["project"]):
        return issue["status"]
    if issue["state"] == "closed":
        return "Closed"
    return next((c for c in board["columns"] if c in issue["labels"]), "Open")


def track(issue, by):
    """Guarda por onde o cartão passou, para o cenário conferir."""
    board = boards[issue["board"]]
    place = column(board, issue)
    if not issue["path"] or issue["path"][-1]["column"] != place:
        issue["path"].append({"column": place, "by": by})


def update_issue(issue, by, add=(), remove=(), state=None):
    before, was = list(issue["labels"]), issue["state"]
    issue["labels"] = [name for name in before if name not in remove] + [name for name in add if name not in before]
    issue["state"] = state or was
    if issue["state"] != was:
        issue["closed_at"] = now() if issue["state"] == "closed" else None
    action = "update" if issue["state"] == was else "close" if state == "closed" else "reopen"
    track(issue, by)
    if action != "update" or before != issue["labels"]:
        issue_changed(issue, by, action, before)


def set_status(issue, by, name):
    if issue["status"] != name:
        issue["status"] = name
        issue["moves"].append({"by": by, "status": name})
        track(issue, by)


def comment(project, iid, by, text):
    issue, change = issues.get((project, iid)), changes.get((project, iid))
    (issue or change)["notes"].append({"by": by, "body": text, "at": now()})
    if is_github(project):
        about = github_issue(issue) if issue else {"number": iid, "pull_request": {}, "user": {"login": change["author"]}}
        github_event(project, "issue_comment", "created", by, issue=about, comment={"body": text, "user": {"login": by}})
        return
    about = {"issue": gitlab_issue(issue)} if issue else {"merge_request": {"iid": iid, "source_branch": change["branch"]}}
    emit(project, "Note Hook", {
        "object_kind": "note", "user": gitlab_user(by), "project": {"path_with_namespace": project},
        "object_attributes": {"note": text, "noteable_type": "Issue" if issue else "MergeRequest"}, **about,
    })


def open_change(project, by, branch):
    iid = number()
    path = "pull" if is_github(project) else "-/merge_requests"
    url = f"{GITHUB if is_github(project) else GITLAB}/{project}/{path}/{iid}"
    changes[project, iid] = {"iid": iid, "project": project, "branch": branch, "author": by, "notes": [], "url": url, "at": now(), "open": True}
    return changes[project, iid]


# ---------------------------------------------------------------- as pessoas

def new_board(data):
    board = f"PVT_{number()}" if is_github(data["project"]) else str(number())
    boards[board] = {"id": board, "name": data["name"], "project": data["project"], "columns": data["columns"]}
    return {"id": board}


def new_issue(data):
    project, by, iid = data["project"], data["by"], number()
    github = is_github(project)
    issue = {
        "iid": iid, "project": project, "board": data["board"], "title": data["title"], "body": data["body"], "author": by, "notes": [],
        "state": "open" if github else "opened", "labels": [] if github or not data.get("column") else [data["column"]],
        "closed_at": None, "status": data.get("column"), "moves": [], "path": [],
    }
    issues[project, iid] = issue
    track(issue, by)
    if github:
        github_event(project, "issues", "opened", by, issue=github_issue(issue))
    else:
        issue_changed(issue, by, "open", [])
    return {"iid": iid}


def drag(data):
    issue, by, target = issues[data["project"], data["iid"]], data["by"], data["column"]
    if is_github(issue["project"]):
        set_status(issue, by, target)
        return {}
    labels = [c for c in boards[issue["board"]]["columns"] if c != target]
    if target == "Closed":
        update_issue(issue, by, state="closed")
    else:
        update_issue(issue, by, add=[target], remove=labels, state="opened")
    return {}


def closing(project, iid):
    """Os MRs ou PRs abertos que fecham a issue: os do branch que termina no número dela."""
    return [c for c in changes.values() if c["project"] == project and c["open"] and c["branch"].endswith(f"-{iid}")]


def merge(data):
    project, by = data["project"], data["by"]
    change = changes[project, data["iid"]]
    change["open"] = False
    if is_github(project):
        # Como um PR com "Closes #N": o merge fecha a issue, e o cartão não anda.
        issue = issues.get((project, int(change["branch"].rpartition("-")[2])))
        if issue and issue["state"] == "open":
            issue["moves"].append({"by": by, "closed": True})
            update_issue(issue, by, state="closed")
        head = {"ref": change["branch"], "repo": {"full_name": project}}
        github_event(project, "pull_request", "closed", by, pull_request={"number": change["iid"], "html_url": change["url"], "merged": True, "head": head})
        return {}
    emit(project, "Merge Request Hook", {
        "object_kind": "merge_request", "user": gitlab_user(by), "project": {"path_with_namespace": project},
        "object_attributes": {
            "iid": change["iid"], "url": change["url"], "action": "merge", "source_branch": change["branch"], "source_project_id": 1, "target_project_id": 1,
        },
    })
    return {}


def see(data):
    """Uma issue como está, com o caminho do cartão e os MRs ou PRs do projeto."""
    issue = issues[data["project"], data["iid"]]
    of_project = [c for c in changes.values() if c["project"] == data["project"]]
    return {"path": issue["path"], "notes": issue["notes"], "state": issue["state"], "changes": of_project}


def repeat(data):
    """Manda de novo o último webhook, como faz quem não recebeu a resposta."""
    events.put(hooks[data["project"]]["last"])
    return {}


def settle(_):
    events.join()
    return {}


def say(data):
    comment(data["project"], data["iid"], data["by"], data["text"])
    return {}


def hook(data):
    hooks[data["project"]] = data
    return {}


ACTIONS = {
    "gancho": hook, "quadro": new_board, "issue": new_issue, "arrastar": drag, "comentar": say, "aceitar": merge, "ver": see, "repetir": repeat,
}


def act(name, data):
    if name == "assentar":  # fora da trava: as entregas em andamento precisam dela
        return settle(data)
    with lock:
        return ACTIONS[name](data)


# ---------------------------------------------------------------- GitLab

def gitlab_board(board):
    return {"id": int(board["id"]), "name": board["name"], "lists": [{"label": {"name": c}} for c in board["columns"]]}


def gitlab_view(issue):
    return {
        "iid": issue["iid"], "title": issue["title"], "description": issue["body"], "state": issue["state"], "labels": issue["labels"],
        "author": {"username": issue["author"]}, "web_url": issue_url(issue), "closed_at": issue["closed_at"],
    }


def gitlab(method, path, query, data, by):
    """Responde (código, corpo), ou None se o pedido não é de um quadro."""
    if path == "/personal_access_tokens/self":
        return 200, {"scopes": ["api"]}
    found = re.fullmatch(r"/projects/([^/]+)(?:/(boards|issues|merge_requests)(?:/(\d+)(/notes|/closed_by)?)?)?", path)
    if not found:
        return None
    project, kind, iid = unquote(found[1]), found[2], int(found[3] or 0)
    if project not in hooks:
        return None
    issue, change = issues.get((project, iid)), changes.get((project, iid))
    if found[4] == "/closed_by":
        return 200, [{"iid": c["iid"], "web_url": c["url"], "state": "opened", "created_at": c["at"]} for c in closing(project, iid)]
    match method, kind, bool(iid), bool(found[4]):
        case "GET", None, _, _:
            return 200, {"default_branch": "main", "visibility": "public"}
        case "GET", "boards", False, _:
            return 200, [gitlab_board(b) for b in boards.values() if b["project"] == project]
        case "GET", "boards", True, _ if str(iid) in boards:
            return 200, gitlab_board(boards[str(iid)])
        case "GET", "issues", False, _:
            labels = parse_qs(query).get("labels", [])
            mine = [i for i in issues.values() if i["project"] == project and i["state"] == "opened"]
            return 200, [gitlab_view(i) for i in mine if all(name in i["labels"] for name in labels)]
        case "GET", "issues", True, False if issue:
            return 200, gitlab_view(issue)
        case "GET", "issues", True, True if issue:
            return 200, [{"author": {"username": n["by"]}, "body": n["body"], "created_at": n["at"]} for n in reversed(issue["notes"])]
        case "PUT", "issues", True, False if issue:
            split = lambda name: [x for x in data.get(name, "").split(",") if x]
            state = {"close": "closed", "reopen": "opened"}.get(data.get("state_event"))
            update_issue(issue, by, split("add_labels"), split("remove_labels"), state)
            return 200, gitlab_view(issue)
        case "POST", "issues" | "merge_requests", True, True if issue or change:
            comment(project, iid, by, data["body"])
            return 201, {}
        case "POST", "merge_requests", False, _:
            made = open_change(project, by, data["source_branch"])
            return 201, {"iid": made["iid"], "web_url": made["url"]}
        case "GET", "merge_requests", True, False if change:
            return 200, {"source_branch": change["branch"], "source_project_id": 1, "target_project_id": 1}
        case "PUT", "merge_requests", True, False if change:
            return 200, {}
    return 404, {"message": "404 Not Found"}


# ---------------------------------------------------------------- GitHub

def github(method, path, data, by):
    """Responde (código, corpo) da API REST."""
    if path == "/user":
        return 200, {"login": by}
    found = re.fullmatch(r"/repos/([^/]+/[^/]+)(?:/(issues|pulls)(?:/(\d+)(/comments|/labels)?)?)?", path)
    if not found or found[1] not in hooks:
        return 404, {"message": "Not Found"}
    project, kind, iid, more = found[1], found[2], int(found[3] or 0), found[4]
    issue, change = issues.get((project, iid)), changes.get((project, iid))
    match method, kind, more:
        case "GET", None, _:
            return 200, {"default_branch": "main"}
        case "GET", "issues", None if issue:
            return 200, github_issue(issue)
        case "GET", "issues", "/comments" if issue:
            return 200, [{"user": {"login": n["by"]}, "body": n["body"], "created_at": n["at"]} for n in issue["notes"]]
        case "POST", "issues", "/comments" if issue or change:
            comment(project, iid, by, data["body"])
            return 201, {}
        case "POST", "issues", "/labels":
            return 200, []
        case "PATCH", "issues", None if issue:
            update_issue(issue, by, state=data["state"])
            return 200, github_issue(issue)
        case "POST", "pulls", None if not iid:
            made = open_change(project, by, data["head"])
            return 201, {"number": made["iid"], "html_url": made["url"]}
        case "GET", "pulls", None if change:
            return 200, {"head": {"ref": change["branch"], "repo": {"full_name": project}}}
    return 404, {"message": "Not Found"}


def project_v2(board):
    field = {"id": f"{board['id']}-status", "options": [{"id": f"op-{c}", "name": c} for c in board["columns"]]}
    return {"id": board["id"], "title": board["name"], "url": f"{GITHUB}/orgs/acme/projects/{board['id']}", "closed": False, "field": field}


def card(issue):
    status = issue["status"] and {"optionId": f"op-{issue['status']}"}
    return {"id": f"PVTI_{issue['iid']}", "isArchived": False, "fieldValueByName": status or None}


def graphql(query, given, by):
    """As consultas que o cliente da plataforma faz, reconhecidas pelo que pedem."""
    if "updateProjectV2ItemFieldValue" in query:
        issue = next(i for i in issues.values() if f"PVTI_{i['iid']}" == given["item"])
        set_status(issue, by, given["option"].removeprefix("op-"))
        return {}
    if "repositoryOwner" in query:  # os quadros são da organização, e não do repositório
        mine = [b for b in boards.values() if is_github(b["project"]) and b["project"].startswith(given["owner"] + "/")]
        return {"repositoryOwner": {"projectsV2": {"nodes": [project_v2(b) for b in mine]}}}
    if "node(id" in query:
        board = boards.get(given["board"])
        if not board or "items(" not in query:
            return {"node": board and project_v2(board)}
        nodes = [
            card(i) | {"content": {"number": i["iid"], "state": i["state"].upper(), "repository": {"nameWithOwner": i["project"]}}}
            for i in issues.values() if i["board"] == board["id"]
        ]
        return {"node": {"items": {"pageInfo": {"hasNextPage": False, "endCursor": ""}, "nodes": nodes}}}
    if "issue(number" not in query:
        return {"repository": {"projectsV2": {"nodes": []}}}
    issue = issues.get((f"{given['owner']}/{given['name']}", given["number"]))
    if not issue:
        return {"repository": {"issue": None}}
    if "closedByPullRequestsReferences" in query:
        nodes = [{"number": c["iid"], "url": c["url"], "state": "OPEN", "createdAt": c["at"]} for c in closing(issue["project"], issue["iid"])]
        return {"repository": {"issue": {"closedByPullRequestsReferences": {"nodes": nodes}}}}
    if "timelineItems" in query:
        nodes = [
            {"__typename": "ClosedEvent", "actor": {"login": m["by"]}} if m.get("closed") else
            {"__typename": "ProjectV2ItemStatusChangedEvent", "actor": {"login": m["by"]}, "status": m["status"], "wasAutomated": False, "project": {"id": issue["board"]}}
            for m in issue["moves"]
        ]
        return {"repository": {"issue": {"timelineItems": {"nodes": nodes}}}}
    nodes = [card(issue) | {"project": project_v2(boards[issue["board"]])}]
    return {"repository": {"issue": {"state": issue["state"].upper(), "projectItems": {"nodes": nodes}}}}
