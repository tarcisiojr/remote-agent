"""Testes da leitura dos resultados repetidos. Rode com make release-test."""
import json
import unittest

import repeat

PACKAGE = "remote-agents/internal/relay"


def event(action, test="", output=None, package=PACKAGE):
    return json.dumps({"Action": action, "Package": package, **({"Test": test} if test else {}), **({"Output": output} if output else {})})


def go_round(*tests):
    """Uma rodada: ("TestA", "pass"), ("TestB", "fail")…"""
    lines = [event("output", output="-test.shuffle 77\n")]
    for test, end in tests:
        lines += [event("run", test), event("output", test, f"    a_test.go:1: {test} {end}\n"), event(end, test)]
    return [*lines, event("fail" if "fail" in dict(tests).values() else "pass")]


class GoTest(unittest.TestCase):
    def setUp(self):
        self.results = repeat.Results()

    def read(self, lines):
        repeat.read_go(lines, self.results)

    def test_tells_the_one_that_varies_from_the_broken_one(self):
        self.read(go_round(("TestVaria", "pass"), ("TestQuebrado", "fail"), ("TestBom", "pass")))
        self.read(go_round(("TestVaria", "fail"), ("TestQuebrado", "fail"), ("TestBom", "pass")))
        text = self.results.report(2)
        self.assertRegex(text, r"### internal/relay TestVaria\n\n\*\*varia\*\*: falhou 1 e passou 1")
        self.assertRegex(text, r"### internal/relay TestQuebrado\n\nfalha sempre: falhou 2")
        self.assertNotIn("TestBom", text)
        self.assertLess(text.index("TestVaria"), text.index("TestQuebrado"))
        self.assertIn("a_test.go:1: TestVaria fail", text)
        self.assertIn("go test -race -count=20 -shuffle=77 -run '^TestVaria$' ./internal/relay", text)

    def test_a_skipped_test_is_not_a_result(self):
        self.read(go_round(("TestPulado", "skip")))
        self.assertFalse(self.results.passed + self.results.failed)

    def test_a_panic_or_timeout_points_to_what_was_running(self):
        self.read([event("run", "TestPronto"), event("pass", "TestPronto"), event("run", "TestPreso"),
                   event("output", "TestPreso", "panic: test timed out after 10m0s\n"), event("fail")])
        self.assertEqual(dict(self.results.failed), {"internal/relay TestPreso": 1})
        self.assertIn("timed out", self.results.report(1))

    def test_a_race_after_the_tests_belongs_to_the_package(self):
        self.read([event("run", "TestA"), event("pass", "TestA"), event("output", output="WARNING: DATA RACE\n"), event("fail")])
        self.assertEqual(dict(self.results.failed), {f"internal/relay {repeat.WHOLE}": 1})
        self.assertIn("DATA RACE", self.results.report(1))

    def test_ignores_what_is_not_an_event(self):
        self.read(["go: downloading x\n", json.dumps({"ImportPath": "x", "Action": "build-output"}), *go_round(("TestA", "pass"))])
        self.assertEqual(self.results.passed["internal/relay TestA"], 1)


class WebTest(unittest.TestCase):
    def vitest(self, status, file_status=None, message=""):
        return {"testResults": [{"name": "/x/web/src/a.test.ts", "status": file_status or status, "message": message, "assertionResults":
                                 [{"status": status, "fullName": "soma", "failureMessages": ["esperava 2"] if status == "failed" else []}] if status else []}]}

    def test_vitest(self):
        results = repeat.Results()
        self.assertFalse(repeat.read_vitest(self.vitest("passed"), results, 5))
        self.assertTrue(repeat.read_vitest(self.vitest("failed"), results, 9))
        text = results.report(2)
        self.assertRegex(text, r"src/a\.test\.ts › soma\n\n\*\*varia\*\*")
        self.assertIn("--sequence.seed=9 src/a.test.ts", text)

    def test_a_file_that_did_not_load(self):
        results = repeat.Results()
        self.assertTrue(repeat.read_vitest(self.vitest(None, "failed", "SyntaxError"), results, 1))
        self.assertIn("SyntaxError", results.report(1))

    def test_playwright(self):
        def report(status):
            spec = {"title": "anexa", "tests": [{"results": [{"status": status, "errors": [{"message": "\x1b[31mnada\x1b[0m"}]}]}]}
            return {"suites": [{"title": "a.spec.ts", "specs": [spec, {"title": "pulado", "tests": [{"results": [{"status": "skipped"}]}]}],
                                "suites": [{"title": "grupo", "specs": [spec]}]}]}
        results = repeat.Results()
        for status in ("passed", "timedOut"):
            repeat.read_playwright(report(status), results)
        self.assertEqual(dict(results.failed), {"a.spec.ts › anexa": 1, "a.spec.ts › grupo › anexa": 1})
        self.assertEqual(results.passed["a.spec.ts › anexa"], 1)
        self.assertIn("\nnada\n", results.report(2))


if __name__ == "__main__":
    unittest.main()
