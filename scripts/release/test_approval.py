"""Testes da aprovação aproveitada pela versão (ADR 0056). Rode com make release-test."""
import contextlib
import copy
import io
import itertools
import os
import pathlib
import re
import tempfile
import unittest
import urllib.error
from unittest import mock

import approval

REPO = "acme/remote-agent"
SHA = "a" * 40
WORKFLOWS = approval.ROOT / ".github/workflows"


def jobs_of(file):
    """{id: texto} dos jobs de um workflow."""
    text = (WORKFLOWS / file).read_text().split("\njobs:\n")[1]
    parts = re.split(r"^  ([a-z0-9-]+):\n", text, flags=re.M)
    return dict(zip(parts[1::2], parts[2::2]))


class FakeAPI:
    """Uma execução aprovada, que cada teste estraga de um jeito."""

    def __init__(self):
        self.run = {"id": 42, "path": approval.WORKFLOW, "event": "push", "head_sha": SHA, "status": "completed",
                    "conclusion": "success", "repository": {"full_name": REPO}, "head_repository": {"full_name": REPO}}
        self.runs = [self.run]
        self.jobs = [{"name": n, "status": "completed", "conclusion": "success"} for n in sorted(approval.JOBS)]
        self.total = None
        self.asked = []

    def get(self, path):
        self.asked.append(path)
        if path.startswith("workflows/"):
            return {"workflow_runs": self.runs}
        return {"total_count": len(self.jobs) if self.total is None else self.total, "jobs": self.jobs}

    def ask(self, sha=SHA):
        return approval.approved_run(REPO, sha, self.get)


class ApprovedRunTest(unittest.TestCase):
    def setUp(self):
        self.api = FakeAPI()

    def test_a_full_run_of_the_same_commit_counts(self):
        self.assertEqual(self.api.ask(), (42, ""))
        self.assertTrue(self.api.asked[0].startswith(f"workflows/ci.yml/runs?head_sha={SHA}&event=push&"))
        self.assertEqual(self.api.asked[1], "runs/42/jobs?filter=latest&per_page=100")

    def test_any_other_run_does_not(self):
        """Mesmo que a API ignore os filtros do pedido."""
        for field, value in {"path": ".github/workflows/outro.yml", "event": "pull_request", "head_sha": "b" * 40,
                             "status": "in_progress", "conclusion": "failure", "id": "42; rm -rf /",
                             "head_repository": {"full_name": "fork/remote-agent"},
                             "repository": {"full_name": "fork/remote-agent"}}.items():
            with self.subTest(field):
                api = FakeAPI()
                api.run[field] = value
                self.assertIsNone(api.ask()[0])
                self.assertEqual(len(api.asked), 1)

    def test_a_workflow_with_the_same_name_does_not(self):
        self.api.run.update(path=".github/workflows/copia.yml", name="CI")
        self.assertIsNone(self.api.ask()[0])

    def test_every_job_is_required(self):
        for job, conclusion in itertools.product(range(len(approval.JOBS)), ["skipped", "failure", "cancelled", "neutral", None]):
            with self.subTest(job=job, conclusion=conclusion):
                api = FakeAPI()
                api.jobs[job]["conclusion"] = conclusion
                run, reason = api.ask()
                self.assertIsNone(run)
                self.assertIn(api.jobs[job]["name"], reason)

    def test_the_cluster_skipped_because_nothing_changed(self):
        self.api.jobs = [j for j in self.api.jobs if not j["name"].startswith("Kubernetes")]
        self.api.jobs.append({"name": "Kubernetes", "status": "completed", "conclusion": "skipped"})
        run, reason = self.api.ask()
        self.assertIsNone(run)
        self.assertIn("Kubernetes / Chart", reason)

    def test_an_unknown_repeated_or_hidden_job_refuses(self):
        extra = {"name": "::set-output name=run::7", "status": "completed", "conclusion": "success"}
        for name, change in {"a mais": lambda a: a.jobs.append(extra),
                             "repetido": lambda a: a.jobs.append(copy.copy(a.jobs[0])),
                             "fora da página": lambda a: setattr(a, "total", 101)}.items():
            with self.subTest(name):
                api = FakeAPI()
                change(api)
                run, reason = api.ask()
                self.assertIsNone(run)
                self.assertNotIn("::", reason)

    def test_a_partial_run_does_not_hide_a_full_one(self):
        """O branch pulou o cluster e a main não, ou o contrário."""
        partial = {**self.api.run, "id": 41}
        self.api.runs = [partial, self.api.run]
        whole = self.api.get

        def get(path):
            return {"total_count": 1, "jobs": self.api.jobs[:1]} if path.startswith("runs/41/") else whole(path)
        self.assertEqual(approval.approved_run(REPO, SHA, get), (42, ""))

    def test_no_run_or_no_commit(self):
        self.api.runs = []
        self.assertIsNone(self.api.ask()[0])
        self.assertIsNone(self.api.ask("main")[0])


class MainTest(unittest.TestCase):
    def call(self, answer):
        with tempfile.TemporaryDirectory() as tmp:
            summary = pathlib.Path(tmp) / "resumo.md"
            env = {"GITHUB_REPOSITORY": REPO, "GH_TOKEN": "t0ken", "GITHUB_STEP_SUMMARY": str(summary)}
            out, err = io.StringIO(), io.StringIO()
            with mock.patch.dict(os.environ, env), mock.patch.object(approval, "approved_run", answer), \
                    contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
                approval.main()
            return out.getvalue(), summary.read_text() + err.getvalue()

    def test_says_where_the_approval_came_from(self):
        out, text = self.call(lambda *_: (42, ""))
        self.assertEqual(out, "run=42\n")
        self.assertIn(f"https://github.com/{REPO}/actions/runs/42", text)

    def test_when_it_cannot_check_the_tests_run(self):
        for error in (urllib.error.URLError("fora do ar"), TimeoutError(), ValueError("<html>"), KeyError("jobs"), TypeError()):
            with self.subTest(type(error).__name__):
                out, text = self.call(mock.Mock(side_effect=error))
                self.assertEqual(out, "run=\n")
                self.assertIn("Os testes rodam nesta execução", text)
                self.assertNotIn("html", text)


class WorkflowTest(unittest.TestCase):
    """O que os arquivos do GitHub dizem, que só apareceria no dia de lançar."""

    def test_the_jobs_are_those_of_the_ci(self):
        found = set()
        for key, text in jobs_of("ci.yml").items():
            [name] = re.findall(r"^    name: (.+)$", text, re.M)
            if key == "kubernetes":
                for job in jobs_of("kubernetes.yml").values():
                    [inner] = re.findall(r"^    name: (.+)$", job, re.M)
                    parts = re.findall(r"^        part: \[(.+)\]$", job, re.M)
                    found |= {f"{name} / " + inner.replace("${{ matrix.part }}", part) for part in (parts[0].split(", ") if parts else [""])}
            elif "matrix." in name:
                found |= {name.replace("${{ matrix.part }}", part) for part in re.findall(r"^          - part: (\S+)$", text, re.M)}
            else:
                found.add(name)
        self.assertEqual(found, approval.JOBS, "um job entrou, saiu ou mudou de nome: atualize JOBS em approval.py")

    def test_only_the_check_reads_the_runs(self):
        for key, text in jobs_of("release.yml").items():
            self.assertEqual("actions: read" in text, key == "approval", key)

    def outcome(self, fixed, event="push", run="", cancelled=False):
        """Percorre a publicação como o GitHub: fixed diz como termina cada job que rodar."""
        jobs, result = jobs_of("release.yml"), {}
        self.assertEqual(list(jobs)[0], "validate")
        for key, text in jobs.items():
            needs = re.findall(r"[a-z]+", (re.findall(r"^    needs: (.+)$", text, re.M) or [""])[0])
            condition = (re.findall(r"^    if: (.+)$", text, re.M) or [""])[0]
            if condition:
                self.assertIn("!cancelled()", condition, key)
                self.assertLessEqual(set(re.findall(r"needs\.([a-z]+)", condition)), set(needs), key)
                values = {n: result[n] for n in needs}
                code = condition.removeprefix("${{ ").removesuffix(" }}").replace("!cancelled()", str(not cancelled))
                code = re.sub(r"needs\.([a-z]+)\.result", lambda m: repr(values[m[1]]), code)
                code = code.replace("needs.approval.outputs.run", repr(run if values.get("approval") == "success" else ""))
                code = code.replace("github.event_name", repr(event)).replace("&&", "and").replace("||", "or")
                runs = eval(code, {"__builtins__": {}})  # só o texto do nosso workflow
            else:
                # Sem condição vale success(), que olha todos os anteriores.
                runs = not cancelled and all(result[n] == "success" for n in needs)
            result[key] = fixed.get(key, "success") if runs else "skipped"
        return result

    def test_an_approved_commit_skips_only_the_tests(self):
        self.assertEqual({k for k, v in self.outcome({}, run="42").items() if v == "skipped"}, {"tests"})

    def test_without_approval_everything_runs(self):
        self.assertNotIn("skipped", self.outcome({}).values())
        self.assertNotIn("skipped", self.outcome({"approval": "failure"}, run="42").values())

    def test_a_rehearsal_does_not_publish(self):
        for run in ("", "42"):
            result = self.outcome({}, event="workflow_dispatch", run=run)
            self.assertEqual((result["verify"], result["publish"], result["announce"]), ("success", "skipped", "skipped"))

    def test_nothing_is_published_after_a_failure(self):
        for job, end, run in itertools.product(("validate", "dependencies", "tests", "build", "verify"), ("failure", "cancelled"), ("", "42")):
            if job == "tests" and run:
                continue  # não rodam
            with self.subTest(job=job, end=end, run=run):
                result = self.outcome({job: end}, run=run)
                self.assertEqual((result["publish"], result["announce"]), ("skipped", "skipped"))
        self.assertEqual(set(self.outcome({}, run="42", cancelled=True).values()), {"skipped"})
        self.assertEqual(self.outcome({"publish": "failure"}, run="42")["announce"], "skipped")


if __name__ == "__main__":
    unittest.main()
