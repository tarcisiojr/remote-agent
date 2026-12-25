"""Testes do chart que não precisam de cluster. Rode com make chart-test."""
import json
import pathlib
import re
import subprocess
import unittest

ROOT = pathlib.Path(__file__).resolve().parents[2]
CHART = ROOT / "deploy/helm/remote-agents"
KYVERNO = ("--api-versions", "policies.kyverno.io/v1/ImageValidatingPolicy")
A, B = "sha256:" + "a" * 64, "sha256:" + "b" * 64
PLATFORM = ("controlplane", "relay", "egress", "web", "sandbox", "dockerd", "web-editor")
CLUSTER_REGISTRY = "10.43.250.250:5000/remote-agents"


def render(*args, images=True, only="signatures"):
    command = ["helm", "template", "ra", CHART, "-n", "ra-control", "--set", "publicURL=https://agents.example.com",
               "--set", "existingSecret=s,relay.tlsSecret=t,auth.mode=dev"]
    if images:
        for name in PLATFORM:
            command += ["--set", f"images.{name}=registry.example.com/ra/{name}:1@{A}"]
    if only:
        command += ["--show-only", f"templates/{only}.yaml"]
    return subprocess.run([*command, *args], capture_output=True, text=True)


def signatures(*args, **options):
    return render("--set", "imageSignatures.enabled=true", *KYVERNO, *args, **options)


REGISTRY = ("--set", "registry.enabled=true,sandboxes.docker.enabled=true,sandboxes.runtimeClass=kata,"
            f"registry.image=registry:2.8.3@{A}")


class HighAvailabilityTest(unittest.TestCase):
    ON = ("--set", "highAvailability.enabled=true,openbaoURL=http://bao:8200")

    def chart(self, *args, only=None):
        out = render(*args, images=False, only=only)
        self.assertEqual(out.returncode, 0, out.stderr)
        return out.stdout

    def deployment(self, app, *args):
        docs = self.chart(*args, only=app).split("\n---\n")
        return next(d for d in docs if "kind: Deployment" in d and f"name: {app} " in d)

    def test_off_by_default(self):
        out = self.chart()
        for text in ("remote-agents.active", "remote-agents.standby", "CP_STANDBY", "RELAY_STANDBY", "controlplane-turn", "PodDisruptionBudget", "ValidatingAdmissionPolicy", "topologySpread", "active-route"):
            self.assertNotIn(text, out)
        for app in ("controlplane", "relay"):
            self.assertIn("type: Recreate", self.deployment(app))

    def test_two_replicas_in_two_nodes(self):
        for app in ("controlplane", "relay", "web"):
            on = self.deployment(app, *self.ON)
            self.assertIn("replicas: 2", on)
            self.assertIn("whenUnsatisfiable: DoNotSchedule", on)
            self.assertIn("minDomains: 2", on)
            loose = self.deployment(app, *self.ON, "--set", "highAvailability.distinctNodes=false")
            self.assertIn("whenUnsatisfiable: ScheduleAnyway", loose)
            self.assertNotIn("minDomains", loose)  # o Kubernetes recusa os dois juntos

    def test_only_the_active_replica_gets_traffic(self):
        out = self.chart(*self.ON)
        for app in ("controlplane", "relay"):
            self.assertRegex(out, rf"selector: \{{ app: {app}, remote-agents.active: .true. \}}")
            self.assertNotIn("type: Recreate", self.deployment(app, *self.ON))
        self.assertEqual(out.count("kind: PodDisruptionBudget"), 3)

    def test_relay_competes_through_every_controlplane(self):
        relay = self.deployment("relay", *self.ON, "--set", "highAvailability.leaseSeconds=30")
        for text in ('remote-agents.standby: "true"', '{ name: RELAY_STANDBY, value: "true" }', '{ name: RELAY_STANDBY_TTL, value: "30s" }',
                     'value: "http://controlplane-turn:8090"', "status.podIP", "path: /readyz", "path: /healthz"):
            self.assertIn(text, relay)
        docs = self.chart(*self.ON, only="availability").split("\n---\n")
        turn = next(d for d in docs if "name: controlplane-turn " in d)
        self.assertIn("publishNotReadyAddresses: true", turn)  # a que espera também leva a vez
        self.assertIn("clusterIP: None", turn)
        self.assertNotIn("remote-agents.active", turn)

    def test_permission_comes_with_its_limit(self):
        out = self.chart(*self.ON, only="availability")
        self.assertIn("resources: [pods], verbs: [list, patch]", out)
        for kind in ("ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding"):
            self.assertIn(f"kind: {kind}\n", out)
        self.assertIn("validationActions: [Deny]", out)
        self.assertIn("failurePolicy: Fail", out)

    def test_refuses_what_would_not_work(self):
        for text, args in {
            "exige openbaoURL": ("--set", "highAvailability.enabled=true"),
            "highAvailability.leaseSeconds": (*self.ON, "--set", "highAvailability.leaseSeconds=5"),
        }.items():
            out = render(*args, images=False, only=None)
            self.assertNotEqual(out.returncode, 0)
            self.assertIn(text, out.stderr)


class WebEditorTest(unittest.TestCase):
    IMAGE = f"registry.example.com/ra/web-editor:1@{A}"

    def chart(self, *args, **options):
        out = render(*args, **options)
        self.assertEqual(out.returncode, 0, out.stderr)
        return out.stdout

    def test_leaves_only_through_the_relay_and_the_proxy(self):
        policy = next(d for d in self.chart(only="sandboxes").split("\n---\n") if "name: web-editor-egress" in d)
        self.assertIn("{ key: remote-agents.web-editor, operator: Exists }", policy)
        self.assertEqual(re.findall(r"app: (\w+) .*?port: (\d+)", policy, re.S), [("egress", "3128"), ("relay", "8080")])

    def test_the_cluster_accepts_only_its_image(self):
        self.assertIn(f"orValue('') == '{self.IMAGE}'", self.chart(*REGISTRY, only="docker"))
        self.assertNotIn("web-editor", self.chart(*REGISTRY, "--set", "images.web-editor=", only="docker"))

    def test_an_installation_without_it(self):
        self.assertIn(f'CP_WEB_EDITOR_IMAGE, value: "{self.IMAGE}"', self.chart(only="controlplane"))
        off = ("--set", "images.web-editor=")
        self.assertIn('CP_WEB_EDITOR_IMAGE, value: "" ', self.chart(*off, only="controlplane"))
        self.assertNotIn("web-editor", self.chart("--set", "imageSignatures.enabled=true", *KYVERNO, *off))

    def test_built_in_the_cluster_it_needs_a_digest(self):
        out = render(*REGISTRY, "--set", f"sandboxes.requireDigest=true,images.web-editor={CLUSTER_REGISTRY}/web-editor:1", only="scan")
        self.assertIn("exige images.web-editor por digest", out.stderr)


class SignaturesTest(unittest.TestCase):
    def policy(self, *args):
        out = signatures(*args)
        self.assertEqual(out.returncode, 0, out.stderr)
        return out.stdout

    def refused(self, text, *args, **options):
        out = signatures(*args, **options)
        self.assertNotEqual(out.returncode, 0, "o chart deveria recusar")
        self.assertIn(text, out.stderr)

    def patterns(self, *args):
        """As expressões do que precisa de assinatura e do que entra só por digest."""
        found = re.findall(r"i\.matches\(r'([^']+)'\)", self.policy(*args))
        return [re.compile(p) for p in found]

    def test_off_by_default(self):
        out = render(only=None, images=False)
        self.assertEqual(out.returncode, 0, out.stderr)
        self.assertNotIn("kyverno", out.stdout.lower())

    def test_says_what_is_missing(self):
        out = render("--set", "imageSignatures.enabled=true")
        self.assertIn("exige o Kyverno 1.20 ou mais novo", out.stderr)
        self.refused("images.controlplane por digest", images=False)
        self.refused("images.agents.claude por digest", "--set", "images.agents.claude=r.example.com/claude:1")
        self.refused("images.previousDockerd[0] por digest", "--set", "images.previousDockerd={r.example.com/dockerd:1}")
        self.refused("registry.image por digest", *REGISTRY, "--set", "registry.image=registry:2.8.3")
        self.refused("identity e issuer", "--set", "imageSignatures.identity=")
        self.refused("identity e issuer", "--set", "imageSignatures.issuer=")
        self.refused("chave pública em PEM", "--set", "imageSignatures.publicKey=abc")
        self.refused("vai de 1 a 30", "--set", "imageSignatures.timeoutSeconds=31")
        self.refused("exige tuf.root", "--set", "imageSignatures.tuf.mirror=https://tuf.example.com")

    def test_platform_images_cannot_skip_the_signature(self):
        self.refused("não pode ser aceito só por digest", "--set", "imageSignatures.trusted={registry.example.com/ra/web}")

    def test_which_images_need_a_signature(self):
        signed, unsigned = self.patterns(*REGISTRY, "--set", f"images.agents.claude=r.example.com:8443/claude:1@{A}",
                                         "--set", "imageSignatures.repositories={old.example.com/ra/web}",
                                         "--set", "imageSignatures.trusted={r.example.com/backup:1}")
        for image in (f"registry.example.com/ra/web:1@{A}", f"registry.example.com/ra/web@{B}",
                      f"registry.example.com/ra/sandbox:0.6.0@{B}", f"old.example.com/ra/web@{A}"):
            self.assertRegex(image, signed)
            self.assertNotRegex(image, unsigned)
        for image in (f"r.example.com:8443/claude:2@{B}", f"r.example.com/backup:9@{B}", f"registry@{A}",
                      f"{CLUSTER_REGISTRY}/blueprint-abc:3@{A}", f"{CLUSTER_REGISTRY}/agent-acme:1@{A}"):
            self.assertRegex(image, unsigned)
            self.assertNotRegex(image, signed)
        for image in ("registry.example.com/ra/web:1", f"registry.example.com/ra/web/x@{A}", f"registry-example.com/ra/web@{A}",
                      f"evil.example.com/registry.example.com/ra/web@{A}", f"registry.example.com/ra/web@{A}\n",
                      f"registry.example.com/ra/web@{A}0", f"{CLUSTER_REGISTRY}/blueprint-abc:3",
                      f"{CLUSTER_REGISTRY}/blueprint-abc/x@{A}", f"{CLUSTER_REGISTRY}/sandbox@{A}", f"x/registry@{A}"):
            # O $ do CEL é o fim do texto; o do Python aceita uma quebra de linha antes.
            for pattern in (signed, unsigned):
                self.assertIsNone(re.fullmatch(pattern.pattern.removesuffix("$"), image), image)

    def test_who_signs(self):
        self.assertIn('subjectRegExp: "^(?:https://github\\\\.com/acme/.*)$"',
                      self.policy("--set-string", r"imageSignatures.identity=https://github\\.com/acme/.*"))
        key = "-----BEGIN PUBLIC KEY-----\nabc\n-----END PUBLIC KEY-----\n"
        out = self.policy("--set-json", "imageSignatures.publicKey=" + json.dumps(key))
        self.assertIn("insecureIgnoreTlog: true", out)
        self.assertNotIn("keyless", out)
        # Sem a chave própria, o registro de transparência é sempre exigido.
        self.assertNotIn("insecure", self.policy())

    def test_audit_only_blocks_nothing(self):
        self.assertIn("validationActions: [Deny]", self.policy())
        self.assertIn("failurePolicy: Fail", self.policy())
        out = self.policy("--set", "imageSignatures.auditOnly=true")
        self.assertIn("validationActions: [Audit]", out)
        self.assertIn("failurePolicy: Ignore", out)

    def test_kyverno_reaches_the_registry(self):
        rule = "kubernetes.io/metadata.name: kyverno"
        self.assertIn(rule, signatures(*REGISTRY, only="registry").stdout)
        self.assertNotIn(rule, render(*REGISTRY, only="registry").stdout)


if __name__ == "__main__":
    unittest.main()
