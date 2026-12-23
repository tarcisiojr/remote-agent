#!/usr/bin/env python3
"""Repete os testes em ordem sorteada e diz quais variam (docs/development/testes-instaveis.md).

Uso: repeat.py go|web|e2e [--rounds N] [--minutes M] [--cpus C] [-- opções do comando]
Sai com 1 se algum teste falhou, mesmo que só uma vez.
"""
import argparse
import collections
import json
import os
import pathlib
import random
import re
import shutil
import subprocess
import sys
import tempfile
import time

ROOT = pathlib.Path(__file__).resolve().parents[2]
WHOLE = "(o pacote inteiro)"
KEEP = 60  # linhas guardadas de cada falha


class Results:
    """Quantas vezes cada teste passou e falhou, com a primeira falha dele."""

    def __init__(self):
        self.passed, self.failed = collections.Counter(), collections.Counter()
        self.first = {}

    def add(self, test, ok, detail="", how=""):
        (self.passed if ok else self.failed)[test] += 1
        if not ok:
            self.first.setdefault(test, (how, detail))

    def report(self, rounds):
        """O texto do resumo, em Markdown."""
        if not self.failed:
            return f"Nenhum teste variou em {rounds} rodada(s): {len(self.passed)} testes.\n"
        out = [f"{len(self.failed)} teste(s) com falha em {rounds} rodada(s).\n"]
        for test in sorted(self.failed, key=lambda t: (-self.passed[t], t)):
            how, detail = self.first[test]
            kind = "**varia**" if self.passed[test] else "falha sempre"
            out.append(f"### {test}\n\n{kind}: falhou {self.failed[test]} e passou {self.passed[test]}." + (f" Para repetir: `{how}`" if how else ""))
            out.append("\n````text\n" + detail.replace("````", "'''").strip() + "\n````\n")
        return "\n".join(out)


def read_go(lines, results):
    """Lê a saída de go test -json de uma rodada."""
    output, open_, failed, seed = collections.defaultdict(list), collections.defaultdict(list), collections.Counter(), {}
    for line in lines:
        try:
            event = json.loads(line)
        except ValueError:
            continue
        action, package, test = event.get("Action"), event.get("Package"), event.get("Test", "")
        if package is None:  # erro de compilação: vem à parte, e o pacote falha em seguida
            continue
        if action == "output":
            output[package, test].append(event["Output"])
            if found := re.match(r"-test\.shuffle (\d+)", event["Output"]):
                seed[package] = found[1]
        elif action == "run":
            open_[package].append(test)
        elif action in ("pass", "fail", "skip") and test:
            if test in open_[package]:
                open_[package].remove(test)
            if action == "fail":
                failed[package] += 1
            if action != "skip":
                results.add(f"{short(package)} {test}", action == "pass", "".join(output[package, test][-KEEP:]), again(package, test, seed))
        elif action == "fail" and (not failed[package] or open_[package]):
            # Pânico, corrida fora de um teste ou prazo: quem estava aberto é o suspeito.
            suspects = open_[package] or [WHOLE]
            detail = "".join((output[package, open_[package][-1]] if open_[package] else [])[-KEEP:] + output[package, ""][-KEEP:])
            for test in suspects:
                results.add(f"{short(package)} {test}", False, detail, again(package, "", seed))


def short(package):
    return package.partition("/")[2] or package


def again(package, test, seed):
    run = f" -run '^{test.partition('/')[0]}$'" if test else ""
    return f"go test -race -count=20 -shuffle={seed.get(package, 'on')}{run} ./{short(package)}"


def read_vitest(report, results, seed):
    """Lê o relatório JSON do Vitest."""
    before = sum(results.failed.values())
    for file in report["testResults"]:
        name = file["name"].partition("/web/")[2] or file["name"]
        how = f"pnpm --dir web exec vitest run --sequence.shuffle --sequence.seed={seed} {name}"
        for test in file["assertionResults"]:
            if test["status"] in ("passed", "failed"):
                results.add(f"{name} › {test['fullName']}", test["status"] == "passed", clip("\n".join(test["failureMessages"] or [])), how)
        if file["status"] == "failed" and not any(t["status"] == "failed" for t in file["assertionResults"]):
            results.add(f"{name} {WHOLE}", False, clip(file.get("message", "")), how)
    return sum(results.failed.values()) > before


def read_playwright(report, results):
    """Lê o relatório JSON do Playwright."""
    def walk(suite, path):
        for spec in suite.get("specs", []):
            for test in spec["tests"]:
                ends = [r for r in test["results"] if r["status"] != "skipped"]
                if ends:
                    errors = "\n\n".join(e.get("message", "") for r in ends for e in r.get("errors", []))
                    results.add(f"{path} › {spec['title']}", all(r["status"] == "passed" for r in ends), clip(plain(errors)))
        for inner in suite.get("suites", []):
            walk(inner, path if inner["title"] == path else f"{path} › {inner['title']}")
    for suite in report["suites"]:
        walk(suite, suite["title"])


def plain(text):
    return re.sub(r"\x1b\[[0-9;]*m", "", text)


def clip(text):
    return "\n".join(text.splitlines()[:KEEP])


def narrow(command, cpus):
    """Deixa o comando com poucos processadores: é onde a folga de um teste acaba."""
    if cpus and shutil.which("taskset"):
        return ["taskset", "-c", f"0-{cpus - 1}", *command]
    if cpus:
        print("sem o taskset: a rodada usa todos os processadores", file=sys.stderr)
    return command


def round_go(results, cpus, extra, _tmp):
    # As opções do make go-check, em ordem sorteada. Mais pacotes juntos do que processadores.
    command = ["go", "test", "-json", "-race", "-covermode=atomic", "-coverpkg=./internal/...", "-count=1", "-shuffle=on",
               "-timeout=20m", "-p=4", *(extra or ["./..."])]
    process = subprocess.Popen(narrow(command, cpus), cwd=ROOT, stdout=subprocess.PIPE, text=True, errors="replace")
    read_go(process.stdout, results)
    return process.wait() == 0


def round_web(results, cpus, extra, tmp):
    seed, file = random.randrange(1 << 31), tmp / "vitest.json"
    file.unlink(missing_ok=True)
    command = ["pnpm", "--dir", "web", "exec", "vitest", "run", "--coverage", "--coverage.reporter=text-summary", "--sequence.shuffle", f"--sequence.seed={seed}",
               "--reporter=json", f"--outputFile={file}", *extra]
    done = subprocess.run(narrow(command, cpus), cwd=ROOT, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, errors="replace")
    said = file.exists() and read_vitest(json.loads(file.read_text()), results, seed)
    if done.returncode and not said:
        # Um erro fora de um teste, ou a cobertura abaixo do piso.
        results.add(f"web {WHOLE}", False, "\n".join(plain(done.stdout).splitlines()[-KEEP:]))
    return done.returncode == 0


def round_e2e(results, _cpus, extra, tmp):
    file = tmp / "playwright.json"
    file.unlink(missing_ok=True)
    done = subprocess.run(["make", "e2e", f"ARGS={' '.join(extra)}"], cwd=ROOT, env={**os.environ, "E2E_RESULTS": str(file)})
    before = sum(results.failed.values())
    if file.exists():
        read_playwright(json.loads(file.read_text()), results)
    if done.returncode and sum(results.failed.values()) == before:
        results.add(f"e2e {WHOLE}", False, "A plataforma não subiu ou não terminou: veja a saída do job.")
    return done.returncode == 0


def annotations(results):
    """As falhas na página da execução, que é pública: os logs exigem uma conta."""
    for test, (_, detail) in list(results.first.items())[:10]:
        kind = "varia" if results.passed[test] else "falha sempre"
        text = "\n".join(line[:300] for line in f"{test}\n{detail}".splitlines()[:30])
        print(f"::error title=Teste que {kind}::" + text.replace("%", "%25").replace("\r", "").replace("\n", "%0A"))


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("suite", choices=["go", "web", "e2e"])
    parser.add_argument("--rounds", type=int, default=5)
    parser.add_argument("--minutes", type=float, default=0, help="não começa outra rodada depois disso")
    parser.add_argument("--cpus", type=int, default=0, help="processadores de cada rodada (só no Linux)")
    argv = sys.argv[1:] if argv is None else argv
    cut = argv.index("--") if "--" in argv else len(argv)
    a, extra = parser.parse_args(argv[:cut]), argv[cut + 1:]
    run = {"go": round_go, "web": round_web, "e2e": round_e2e}[a.suite]
    results, start, done = Results(), time.monotonic(), 0
    with tempfile.TemporaryDirectory() as tmp:
        while done < a.rounds and not (done and a.minutes and time.monotonic() - start > a.minutes * 60):
            began = time.monotonic()
            ok = run(results, a.cpus, extra, pathlib.Path(tmp))
            done += 1
            if ok and not results.passed:
                sys.exit("nenhum teste rodou")
            if not ok and not results.failed:
                results.add(f"{a.suite} {WHOLE}", False, "O comando falhou sem dizer qual teste: veja a saída acima.")
            print(f"rodada {done}/{a.rounds}: {'ok' if ok else 'FALHA'} em {time.monotonic() - began:.0f} s", file=sys.stderr, flush=True)
    text = results.report(done)
    print(text)
    if summary := os.environ.get("GITHUB_STEP_SUMMARY"):
        with open(summary, "a", encoding="utf-8") as file:
            file.write(text)
    if os.environ.get("GITHUB_ACTIONS"):
        annotations(results)
    return 1 if results.failed else 0


if __name__ == "__main__":
    sys.exit(main())
