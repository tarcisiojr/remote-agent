"""Testes de migrations-check.sh, num repositório Git descartável."""
import pathlib
import subprocess
import tempfile
import unittest

SCRIPT = pathlib.Path(__file__).resolve().parent / "migrations-check.sh"
PASTA = "internal/controlplane/pgstore/migrations"


class MigrationsCheckTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.repo = pathlib.Path(tmp.name) / "repo"
        self.repo.mkdir()
        self.git("init", "-q", "-b", "main")
        self.main = self.commit({f"{PASTA}/0001_inicial.sql": "CREATE TABLE a (id int, nome text, criado_em timestamptz);\n",
                                 f"{PASTA}/0002_índice.sql": "CREATE INDEX ON a (id);\n", "README.md": "um\n"})
        self.main_is(self.main)
        self.git("checkout", "-q", "-b", "mudanca")

    def git(self, *args, cwd=None):
        return subprocess.run(["git", "-c", "user.name=Ana", "-c", "user.email=ana@example.com", "-c", "commit.gpgsign=false", *args],
                              cwd=cwd or self.repo, check=True, capture_output=True, text=True).stdout.strip()

    def main_is(self, commit):
        self.git("update-ref", "refs/remotes/origin/main", commit)

    def commit(self, files):
        """Grava os arquivos (None apaga) e devolve o commit."""
        for name, content in files.items():
            path = self.repo / name
            if content is None:
                path.unlink()
                continue
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(content)
        self.git("add", "-A")
        self.git("commit", "-q", "-m", "mudança")
        return self.git("rev-parse", "HEAD")

    def check(self, *base, cwd=None):
        return subprocess.run(["sh", SCRIPT, *base], cwd=cwd or self.repo, capture_output=True, text=True)

    def assert_passes(self, *base, **kw):
        result = self.check(*base, **kw)
        self.assertEqual(result.returncode, 0, result.stderr)

    def assert_refuses(self, name, *base, **kw):
        result = self.check(*base, **kw)
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertIn(name, result.stderr)

    def test_adding_passes(self):
        self.commit({f"{PASTA}/0003_nova.sql": "SELECT 1;\n", "README.md": "dois\n"})
        self.assert_passes()

    def test_editing_is_refused(self):
        self.commit({f"{PASTA}/0002_índice.sql": "CREATE INDEX ON a (nome);\n"})
        self.assert_refuses("0002_índice.sql")

    def test_renaming_is_refused(self):
        self.git("mv", f"{PASTA}/0001_inicial.sql", f"{PASTA}/0001_primeira.sql")
        self.commit({})
        self.assert_refuses("0001_inicial.sql")

    def test_deleting_is_refused(self):
        self.commit({f"{PASTA}/0001_inicial.sql": None})
        self.assert_refuses("0001_inicial.sql")

    def test_a_change_hidden_among_commits_is_refused(self):
        self.commit({f"{PASTA}/0001_inicial.sql": "SELECT 1;\n"})
        self.commit({"README.md": "dois\n"})
        self.assert_refuses("0001_inicial.sql")

    def test_a_migration_not_yet_in_main_can_change(self):
        self.commit({f"{PASTA}/0003_nova.sql": "SELECT 1;\n"})
        self.commit({f"{PASTA}/0003_nova.sql": "SELECT 2;\n"})
        self.assert_passes()

    def test_a_branch_behind_main_passes(self):
        self.commit({"README.md": "dois\n"})
        self.git("checkout", "-q", "main")
        self.main_is(self.commit({f"{PASTA}/0003_de_outro.sql": "SELECT 1;\n"}))
        self.git("checkout", "-q", "mudanca")
        self.assert_passes()

    def test_push_to_main_compares_with_the_previous_commit(self):
        self.git("checkout", "-q", "main")
        self.main_is(self.commit({f"{PASTA}/0001_inicial.sql": "SELECT 1;\n"}))
        self.assert_refuses("0001_inicial.sql", self.main)
        self.assert_passes()  # sem a base, a main só se compara com ela mesma

    def test_without_a_previous_commit_compares_with_main(self):
        self.commit({f"{PASTA}/0001_inicial.sql": "SELECT 1;\n"})
        for base in ("", "0" * 40):
            with self.subTest(base):
                self.assert_refuses("0001_inicial.sql", base)

    def test_runs_from_any_folder(self):
        self.commit({f"{PASTA}/0001_inicial.sql": "SELECT 1;\n"})
        self.assert_refuses("0001_inicial.sql", cwd=self.repo / "internal")

    def test_missing_history_fails(self):
        self.assertEqual(self.check("f" * 40).returncode, 2)
        self.git("commit", "-q", "--allow-empty", "-m", "vazio")
        raso = self.repo.parent / "raso"
        self.git("clone", "-q", "--depth", "1", "--branch", "mudanca", f"file://{self.repo}", str(raso), cwd=self.repo.parent)
        self.assertEqual(self.check(cwd=raso).returncode, 2)
        self.assertEqual(self.check(self.main, cwd=raso).returncode, 2)


if __name__ == "__main__":
    unittest.main()
