"""Testes das regras de versão e da publicação. Rode com make release-test."""
import contextlib
import hashlib
import io
import json
import os
import pathlib
import re
import shutil
import subprocess
import tempfile
import unittest

import release

HERE = pathlib.Path(__file__).resolve().parent
CHANGELOG = """# Changelog

## [Não lançado]

### Adicionado

- Coisa nova.

## [1.2.0] - 2026-01-02

- Texto da 1.2.0.

[Não lançado]: https://example.com/compare
"""

# Um registry de mentira: guarda cada referência num arquivo e anota os comandos.
FAKE_ORAS = r"""#!/bin/sh
set -eu
echo "oras $*" >> "$STATE/log"
command="$1"; shift
[ "${FLAKY:-}" != "oras-$command" ] || . "$STATE/../flaky"
case "${1:-}" in *-plain-http) shift ;; esac
file() { echo "$STATE/$(echo "$1" | tr '/:@' '___')"; }
case "$command" in
  cp) for last; do from="${to:-}" to="$last"; done; [ "${FAIL_ON:-}" != "$to" ] || exit 1
    echo "${from#*@}" > "$(file "$to@${from#*@}")"; echo "${LATE:-0}" > "$(file "$to@${from#*@}").late" ;;
  tag) echo "${1#*@}" > "$(file "${1%@*}:$2")" ;;
  resolve)
    [ -z "${RESOLVE_ERROR:-}" ] || { echo "$RESOLVE_ERROR" >&2; exit 1; }
    late="$(cat "$(file "$1").late" 2>/dev/null || echo 0)"
    [ "$late" = 0 ] || { echo $((late - 1)) > "$(file "$1").late"; echo "Error: $1: not found" >&2; exit 1; }
    cat "$(file "$1")" 2>/dev/null || { echo "Error: $1: not found" >&2; exit 1; } ;;
esac
"""
FAKE_COSIGN = """#!/bin/sh
echo "cosign $*" >> "$STATE/log"
[ "${FLAKY:-}" != "cosign-$1" ] || . "$STATE/../flaky"
[ "${FAIL_ON:-}" != "cosign-$1" ]
"""
# Falha uma vez sim, outra não, antes de fazer qualquer coisa.
FLAKY = """if [ ! -e "$STATE/flaked" ]; then : > "$STATE/flaked"; echo "Error response from registry: sha256:c0: not found" >&2; exit 1; fi
rm "$STATE/flaked"
"""


class Folder(unittest.TestCase):
    def setUp(self):
        self.tmp = pathlib.Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, self.tmp)

    def fails(self, text, function, *args):
        with self.assertRaisesRegex(release.ReleaseError, text):
            function(*args)


class VersionTest(unittest.TestCase):
    def test_accepts_only_final_and_candidate(self):
        self.assertEqual(release.split_version("1.20.3"), ("1.20.3", False))
        self.assertEqual(release.split_version("0.1.0-rc.12"), ("0.1.0", True))
        for bad in ["", "1.2", "01.2.3", "1.2.3-beta.1", "1.2.3-rc", "1.2.3-rc.01", "1.2.3+x", "1.2.3\n", "1.2.3;id", "$(id)"]:
            with self.subTest(bad), self.assertRaises(release.ReleaseError):
                release.split_version(bad)


class CheckTest(Folder):
    def setUp(self):
        super().setUp()
        chart = self.tmp / release.CHART
        chart.mkdir(parents=True)
        self.write_chart("1.2.0")
        (self.tmp / "CHANGELOG.md").write_text(CHANGELOG)
        self.git("init", "-q", "-b", "main")
        self.git("add", "-A")
        self.commit()
        self.git("update-ref", "refs/remotes/origin/main", "HEAD")

    def git(self, *args):
        subprocess.run(["git", *args], cwd=self.tmp, check=True, stdout=subprocess.DEVNULL)

    def commit(self):
        self.git("-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false",
                 "commit", "-q", "--allow-empty", "-m", "x")

    def write_chart(self, version, app=None, images=None):
        chart = self.tmp / release.CHART
        (chart / "Chart.yaml").write_text(f'apiVersion: v2\nversion: {version}\nappVersion: "{app or version}"\n')
        lines = [f"  {i}: ghcr.io/acme/remote-agents/{i}:{images or version}" for i in release.IMAGES]
        (chart / "values.yaml").write_text("images:\n" + "\n".join(lines) + "\n")

    def check(self, tag):
        return release.check(self.tmp, tag, "main")

    def test_final_candidate_and_rehearsal(self):
        self.assertEqual(self.check("v1.2.0"), ("1.2.0", False))
        self.assertEqual(self.check("v1.2.0-rc.3"), ("1.2.0-rc.3", True))
        self.assertEqual(self.check(""), ("1.2.0-rc.0", True))

    def test_tag_must_match_the_chart(self):
        self.fails("Chart.yaml está em 1.2.0", self.check, "v1.3.0")
        self.fails("começar com v", self.check, "1.2.0")

    def test_chart_must_agree_with_itself(self):
        self.write_chart("1.2.0", app="1.1.0")
        self.fails("precisam ser iguais", self.check, "v1.2.0")
        self.write_chart("1.2.0", images="1.1.0")
        self.fails("images.controlplane", self.check, "v1.2.0")
        self.write_chart("1.2.0-rc.1")
        self.fails("versão final", self.check, "v1.2.0-rc.1")

    def test_commit_must_be_in_main(self):
        self.commit()
        self.fails("não está na main", self.check, "v1.2.0")

    def test_changelog_must_have_the_version(self):
        self.write_chart("1.3.0")
        self.fails("não tem o texto da versão 1.3.0", self.check, "v1.3.0")
        self.assertEqual(self.check("v1.3.0-rc.1"), ("1.3.0-rc.1", True))  # usa o não lançado
        (self.tmp / "CHANGELOG.md").write_text(CHANGELOG.replace("[1.2.0] - 2026-01-02", "[1.3.0]"))
        self.fails("precisa da data", self.check, "v1.3.0")


class NotesTest(Folder):
    def test_only_the_section_of_the_version(self):
        (self.tmp / "CHANGELOG.md").write_text(CHANGELOG)
        self.assertEqual(release.notes(self.tmp, "1.2.0"), "- Texto da 1.2.0.")
        self.assertEqual(release.notes(self.tmp, "1.3.0-rc.1"), "### Adicionado\n\n- Coisa nova.")


class RepositoryTest(unittest.TestCase):
    """O repositório de verdade: o que quebraria só no dia de lançar."""

    def test_chart_and_changelog_are_ready(self):
        self.assertTrue(release.check(release.ROOT, "", "main")[1])
        self.assertIn(release.UNRELEASED, release.changelog(release.ROOT))

    def test_every_base_image_is_pinned(self):
        files = [*(release.ROOT / "deploy/images").glob("*.Dockerfile"), HERE / "tools.Dockerfile"]
        for file in files:
            text = file.read_text()
            stages = set(re.findall(r"^FROM .* AS (\S+)$", text, re.M)) | {"scratch"}
            for image in re.findall(r"^FROM (\S+)", text, re.M):
                with self.subTest(file=file.name, image=image):
                    self.assertTrue(image in stages or re.search(r"@sha256:[0-9a-f]{64}$", image))

    def test_agent_images_are_not_published(self):
        self.assertFalse([i for i in release.IMAGES if i.startswith("agent-")])


def put(layout, data):
    digest = hashlib.sha256(data).hexdigest()
    blobs = layout / "blobs/sha256"
    blobs.mkdir(parents=True, exist_ok=True)
    (blobs / digest).write_bytes(data)
    return f"sha256:{digest}"


def make_layout(layout, arch, attested=True):
    """Imita a saída do buildx: um índice com a imagem e o atestado dela."""
    image = put(layout, f"imagem {layout.name}".encode())
    manifests = [{"digest": image, "size": 1, "platform": {"os": "linux", "architecture": arch}}]
    if attested:
        manifests.append({"digest": put(layout, f"atestado {layout.name}".encode()), "size": 1,
                          "platform": {"os": "unknown", "architecture": "unknown"},
                          "annotations": {"vnd.docker.reference.digest": image}})
    index = put(layout, json.dumps({"manifests": manifests}).encode())
    (layout / "index.json").write_text(json.dumps({"manifests": [{"digest": index}]}))
    return layout


class MergeTest(Folder):
    platforms = ["linux/amd64", "linux/arm64"]

    def merge(self, *sources, platforms=None):
        return release.merge(sources, self.tmp / "out", platforms or self.platforms, {"v": "1"})

    def test_one_index_with_images_and_attestations(self):
        a, b = make_layout(self.tmp / "a", "amd64"), make_layout(self.tmp / "b", "arm64")
        digest = self.merge(a, b)
        self.assertEqual(release.layout_digest(self.tmp / "out"), digest)
        index = release.read_json(release.blob(self.tmp / "out", digest))
        self.assertEqual(len(index["manifests"]), 4)
        for m in index["manifests"]:
            self.assertTrue(release.blob(self.tmp / "out", m["digest"]).exists())
        self.assertEqual(self.merge(a, b), digest)  # repetir dá o mesmo digest

    def test_refuses_incomplete_or_changed_builds(self):
        a, b = make_layout(self.tmp / "a", "amd64"), make_layout(self.tmp / "b", "arm64", attested=False)
        self.fails("arquiteturas esperadas", self.merge, a)
        self.fails("falta o SBOM", self.merge, a, b)
        next((a / "blobs/sha256").iterdir()).write_text("trocado")
        self.fails("não bate com o digest", self.merge, a)

    def test_digest_cannot_escape_the_folder(self):
        self.fails("digest inválido", release.blob, self.tmp, "sha256:../../etc/passwd")


class PinTest(Folder):
    def test_chart_points_to_digests(self):
        refs = {i: f"ghcr.io/acme/remote-agents/{i}:1.0.0@sha256:{'a' * 64}" for i in release.IMAGES}
        release.pin_chart(release.ROOT, self.tmp / "chart", refs, "https://github.com/acme/fork.x")
        values = (self.tmp / "chart/values.yaml").read_text()
        for ref in refs.values():
            self.assertIn(ref, values)
        self.assertIn('    claude: ""', values)
        # A assinatura exigida é a de quem publica, também num fork.
        self.assertIn(r"  identity: https://github\.com/acme/fork\.x/\.github/workflows/release\.yml@refs/tags/v[0-9].*", values)
        refs["web"] = "ghcr.io/acme/remote-agents/web:1.0.0"
        self.fails("web sem digest", release.pin_chart, release.ROOT, self.tmp / "chart", refs, "https://github.com/acme/x")


class ScriptsTest(Folder):
    def test_tool(self):
        def tool(name):
            return subprocess.run(["sh", HERE / "tool.sh", name], capture_output=True, text=True)
        self.assertRegex(tool("trivy").stdout, r"^\S+trivy:\S+@sha256:[0-9a-f]{64}\n$")
        self.assertNotEqual(tool("nada").returncode, 0)

    def test_images_command(self):
        out = io.StringIO()
        with contextlib.redirect_stdout(out):
            release.main(["images"])
        self.assertEqual(out.getvalue().split(), release.IMAGES)


    def test_scan_needs_a_target(self):
        for mode in ("layout", "image"):
            with self.subTest(mode):
                r = subprocess.run(["sh", HERE / "scan.sh", mode], capture_output=True, text=True,
                                   env={**os.environ, "TRIVY_CACHE": str(self.tmp)})
                self.assertNotEqual(r.returncode, 0)
                self.assertIn("ao menos um alvo", r.stderr)


class SwallowedFailureTest(unittest.TestCase):
    """Uma falha antes de um | ou dentro de um $(…) não pode passar por sucesso."""

    workflows = sorted((release.ROOT / ".github/workflows").glob("*.yml"))

    def test_every_workflow_uses_pipefail(self):
        self.assertTrue(self.workflows)
        for file in self.workflows:
            with self.subTest(file.name):
                text = file.read_text()
                self.assertRegex(text, r"(?m)^defaults:\n  run:\n    shell: bash\b")
                self.assertEqual(len(re.findall(r"\bshell:", text)), 1)

    def test_validate_step_fails_with_a_wrong_tag(self):
        text = (release.ROOT / ".github/workflows/release.yml").read_text()
        [command] = re.findall(r"^ +run: (.*release\.py check .*)$", text, re.M)
        with tempfile.NamedTemporaryFile() as output:
            env = {**os.environ, "TAG": "v9999.0.0", "BRANCH": "main", "GITHUB_OUTPUT": output.name}
            # É assim que o GitHub executa um passo com shell: bash.
            r = subprocess.run(["bash", "--noprofile", "--norc", "-eo", "pipefail", "-c", command],
                               cwd=release.ROOT, env=env, capture_output=True, text=True)
        self.assertNotEqual(r.returncode, 0)
        self.assertIn("a tag é v9999.0.0", r.stderr)

    def test_loops_do_not_read_from_a_command(self):
        for file in [*self.workflows, *HERE.glob("*.sh")]:
            with self.subTest(file.name):
                self.assertNotRegex(file.read_text(), r"(for \w+ in|set --) [^\n;]*\$\(")


class ChangedTest(Folder):
    def git(self, *args):
        return subprocess.run(["git", "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", *args],
                              cwd=self.tmp, check=True, capture_output=True, text=True).stdout.strip()

    def commit(self, name):
        file = self.tmp / name
        file.parent.mkdir(parents=True, exist_ok=True)
        file.write_text(name)
        self.git("add", "-A")
        self.git("commit", "-q", "-m", "x")
        return self.git("rev-parse", "HEAD")

    def changed(self, base, what="deps"):
        return subprocess.run(["sh", HERE / "changed.sh", what, base], cwd=self.tmp, capture_output=True).returncode == 0

    def test_scans_only_when_dependencies_or_the_scan_change(self):
        self.git("init", "-q")
        base = self.commit("README.md")
        for name, expected in (("web/src/app.ts", False), ("go.mod", True), ("web/pnpm-lock.yaml", True), ("e2e/package.json", True),
                               (".trivyignore.yaml", True), ("scripts/release/tools.Dockerfile", True), ("docs/go.mod.md", False)):
            with self.subTest(name):
                head = self.commit(name)
                self.assertEqual(self.changed(base), expected)
                base = head

    def test_installs_the_chart_only_when_something_it_uses_changes(self):
        self.git("init", "-q")
        base = self.commit("README.md")
        for name, expected in (("web/src/app.ts", False), ("docs/operations/backup.md", False), ("internal/controlplane/api/server.go", False),
                               ("deploy/helm/remote-agents/values.yaml", True), ("deploy/k8s/test.sh", True), ("deploy/images/go.Dockerfile", True),
                               ("cmd/relay/main.go", True), ("internal/controlplane/provider/kubernetes.go", True), ("go.sum", True),
                               ("internal/controlplane/pgstore/migrations/0099_x.sql", True), ("internal/controlplane/pgstore/store.go", False), ("internal/standby/guard.go", True),
                               (".github/workflows/kubernetes.yml", True), (".github/workflows/ci.yml", False), ("scripts/release/changed.sh", True)):
            with self.subTest(name):
                head = self.commit(name)
                self.assertEqual(self.changed(base, "chart"), expected)
                base = head

    def test_refuses_an_unknown_kind(self):
        r = subprocess.run(["sh", HERE / "changed.sh", "tudo", ""], capture_output=True, text=True)
        self.assertEqual(r.returncode, 2)

    def test_scans_when_the_base_is_unknown(self):
        self.git("init", "-q")
        self.commit("README.md")
        for base in ("", "0" * 40, "f" * 40):
            with self.subTest(base):
                self.assertTrue(self.changed(base))
                self.assertTrue(self.changed(base, "chart"))


class PublishTest(Folder):
    def setUp(self):
        super().setUp()
        self.items = [*release.IMAGES, "chart"]
        self.release_dir = self.tmp / "release"
        for item in self.items:
            make_layout(self.release_dir / item, "amd64")
        for name, text in (("oras", FAKE_ORAS), ("cosign", FAKE_COSIGN)):
            (self.tmp / "bin").mkdir(exist_ok=True)
            (self.tmp / "bin" / name).write_text(text)
            (self.tmp / "bin" / name).chmod(0o755)
        (self.tmp / "state").mkdir()
        (self.tmp / "flaky").write_text(FLAKY)

    def publish(self, **env):
        log = self.tmp / "state/log"
        log.write_text("")
        env = {**os.environ, "PATH": f"{self.tmp}/bin:{os.environ['PATH']}", "STATE": str(self.tmp / "state"),
               "SIGN": "1", "VISIBLE_WAIT": "0", "SEND_WAIT": "0", "GITHUB_WORKFLOW_REF": "acme/ra/.github/workflows/release.yml@refs/tags/v1.0.0", **env}
        r = subprocess.run(["sh", HERE / "publish.sh", self.release_dir, "1.0.0", "ghcr.io/acme"],
                           env=env, capture_output=True, text=True)
        return r, log.read_text().splitlines()

    def test_tags_come_last_and_the_chart_after_the_images(self):
        r, log = self.publish()
        self.assertEqual(r.returncode, 0, r.stderr)
        steps = [" ".join(line.split()[:2]) for line in log]
        n = len(self.items)
        self.assertEqual(steps, ["oras cp"] * n + ["oras resolve"] * 2 * n + ["cosign sign", "cosign verify"] * n + ["oras tag"] * n)
        self.assertIn("/charts/remote-agents@", log[-1])
        for line in log:
            if line.startswith("cosign"):
                self.assertRegex(line, r"@sha256:[0-9a-f]{64}$")
            if line.startswith("oras cp"):  # com o digest no destino, o oras releria o que enviou
                self.assertRegex(line, r"@sha256:[0-9a-f]{64} ghcr\.io/acme/[a-z/-]+$")
        self.assertIn("--certificate-identity https://github.com/acme/ra/.github/workflows/release.yml@refs/tags/v1.0.0", "\n".join(log))

    def test_waits_for_the_registry_to_show_what_was_sent(self):
        r, log = self.publish(LATE="3")
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("oras tag", log[-1])

    def test_gives_up_on_what_never_shows(self):
        r, log = self.publish(LATE="9", VISIBLE_TRIES="4")
        self.assertNotEqual(r.returncode, 0)
        self.assertIn("não apareceu no registry", r.stderr)
        self.assertFalse([line for line in log if line.startswith(("oras tag", "cosign"))])

    def test_tries_again_what_the_registry_refuses_for_an_instant(self):
        for step in ("oras-cp", "cosign-sign", "cosign-verify", "oras-tag"):
            with self.subTest(step):
                r, log = self.publish(FLAKY=step)
                self.assertEqual(r.returncode, 0, r.stderr)
                sent = [line for line in log if line.startswith(step.replace("-", " "))]
                self.assertEqual(len(sent), 2 * len(self.items))
                self.assertIn("/charts/remote-agents@", log[-1])

    def test_repeating_is_safe(self):
        self.publish()
        r, _ = self.publish()
        self.assertEqual(r.returncode, 0, r.stderr)

    def test_a_published_tag_is_not_overwritten(self):
        self.publish()
        shutil.rmtree(self.release_dir / "relay")
        make_layout(self.release_dir / "relay", "arm64")
        r, log = self.publish()
        self.assertNotEqual(r.returncode, 0)
        self.assertIn("relay:1.0.0 já existe com outro conteúdo", r.stderr)
        self.assertFalse([line for line in log if line.startswith(("oras tag", "cosign"))])

    def test_failures_in_the_middle_leave_no_tag(self):
        for env in ({"FAIL_ON": "ghcr.io/acme/remote-agents/web"}, {"FAIL_ON": "cosign-sign"},
                    {"FAIL_ON": "cosign-verify"}, {"RESOLVE_ERROR": "denied: permission_denied"}):
            with self.subTest(env):
                r, log = self.publish(**env)
                self.assertNotEqual(r.returncode, 0)
                self.assertFalse([line for line in log if line.startswith("oras tag")])
                if step := env.get("FAIL_ON"):
                    self.assertEqual(len([line for line in log if step.replace("cosign-", "cosign ") in line]), 6)


if __name__ == "__main__":
    unittest.main()
