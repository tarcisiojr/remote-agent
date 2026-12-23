"""Um Sigstore de mentira, para testar a política de assinatura sem a internet.

Faz o que o cosign grava e o Kyverno confere: um certificado curto com a identidade
de quem assinou, a prova do log de certificados, a entrada do registro de
transparência e o repositório TUF com as chaves de todos. O formato é o das imagens
publicadas. Só a biblioteca padrão e o openssl."""
import base64
import hashlib
import json
import pathlib
import subprocess
import tempfile
import time

BUNDLE = "application/vnd.dev.sigstore.bundle.v0.3+json"
SIGNED = "https://sigstore.dev/cosign/sign/v1"
ISSUER = "https://token.actions.githubusercontent.com"
DAY = 86400


def b64(data):
    return base64.b64encode(data).decode()


def compact(value):
    return json.dumps(value, sort_keys=True, separators=(",", ":"), ensure_ascii=False)


# --- DER, o bastante para um certificado

def der(tag, *parts):
    body = b"".join(parts)
    size = len(body)
    if size < 128:
        return bytes([tag, size]) + body
    length = size.to_bytes((size.bit_length() + 7) // 8, "big")
    return bytes([tag, 0x80 | len(length)]) + length + body


def seq(*parts):
    return der(0x30, *parts)


def integer(value):
    return der(0x02, value.to_bytes(value.bit_length() // 8 + 1, "big"))


def octets(data):
    return der(0x04, data)


def oid(dotted):
    first, second, *rest = map(int, dotted.split("."))
    out = bytes([first * 40 + second])
    for n in rest:
        chunk = [n & 0x7F]
        while n := n >> 7:
            chunk.insert(0, 0x80 | n & 0x7F)
        out += bytes(chunk)
    return der(0x06, out)


def when(at):
    return der(0x17, time.strftime("%y%m%d%H%M%SZ", time.gmtime(at)).encode())


def extension(dotted, value, critical=False):
    return seq(oid(dotted), der(0x01, b"\xff") if critical else b"", octets(value))


ECDSA_SHA256 = seq(oid("1.2.840.10045.4.3.2"))
CA_NAME = seq(der(0x31, seq(oid("2.5.4.3"), der(0x0C, b"ca de teste"))))


class Key:
    """Uma chave P-256, guardada só enquanto o processo vive."""

    def __init__(self):
        self.pem = self._openssl("genpkey", "-algorithm", "EC", "-pkeyopt", "ec_paramgen_curve:P-256")
        self.public_pem = self._with_key("pkey", "-pubout").decode()
        self.public = self._with_key("pkey", "-pubout", "-outform", "DER")
        self.id = hashlib.sha256(self.public).digest()

    @staticmethod
    def _openssl(*args, data=None):
        return subprocess.run(["openssl", *args], input=data, stdout=subprocess.PIPE, stderr=subprocess.PIPE, check=True).stdout

    def _with_key(self, command, *args, data=None):
        flag = "-sign" if command == "dgst" else "-in"
        with tempfile.NamedTemporaryFile() as f:  # nasce com acesso só do dono
            f.write(self.pem)
            f.flush()
            return self._openssl(command, *args, flag, f.name, data=data)

    def sign(self, data):
        return self._with_key("dgst", "-sha256", data=data)


class Sigstore:
    """A autoridade, os dois registros e as chaves deles."""

    def __init__(self):
        self.ca, self.certlog, self.rekor, self.tuf = Key(), Key(), Key(), Key()
        self.since = int(time.time()) - DAY
        extensions = [extension("2.5.29.19", seq(der(0x01, b"\xff")), critical=True),
                      extension("2.5.29.15", der(0x03, b"\x01\x06"), critical=True),
                      extension("2.5.29.14", octets(self.ca.id[:20]))]
        tbs = self._tbs(1, self.ca, CA_NAME, self.since, self.since + 30 * DAY, extensions)
        self.root = self._certificate(tbs)

    def _tbs(self, serial, key, subject, start, end, extensions):
        return seq(der(0xA0, integer(2)), integer(serial), ECDSA_SHA256, CA_NAME, seq(when(start), when(end)),
                   subject, key.public, der(0xA3, seq(*extensions)))

    def _certificate(self, tbs):
        return seq(tbs, ECDSA_SHA256, der(0x03, b"\0" + self.ca.sign(tbs)))

    def _leaf(self, key, identity, issuer, at):
        extensions = [extension("2.5.29.15", der(0x03, b"\x07\x80"), critical=True),
                      extension("2.5.29.37", seq(oid("1.3.6.1.5.5.7.3.3"))),
                      extension("2.5.29.35", seq(der(0x80, self.ca.id[:20]))),
                      extension("2.5.29.17", seq(der(0x86, identity.encode())), critical=True),
                      extension("1.3.6.1.4.1.57264.1.1", issuer.encode()),
                      extension("1.3.6.1.4.1.57264.1.8", der(0x0C, issuer.encode()))]
        fields = (int.from_bytes(key.id[:8], "big"), key, seq(), at - 60, at + 540)
        # O log de certificados assina o certificado ainda sem a prova, que entra nele.
        tbs = self._tbs(*fields, extensions)
        stamp = (at * 1000).to_bytes(8, "big")
        entry = b"\0\0" + stamp + b"\0\1" + self.ca.id + len(tbs).to_bytes(3, "big") + tbs + b"\0\0"
        signature = self.certlog.sign(entry)
        proof = b"\0" + self.certlog.id + stamp + b"\0\0" + b"\4\3" + len(signature).to_bytes(2, "big") + signature
        proof = len(proof).to_bytes(2, "big") + proof
        proof = len(proof).to_bytes(2, "big") + proof
        return self._certificate(self._tbs(*fields, extensions + [extension("1.3.6.1.4.1.11129.2.4.2", octets(proof))]))

    def _log_entry(self, envelope, payload, signature, certificate, at):
        pem = f"-----BEGIN CERTIFICATE-----\n{base64.encodebytes(certificate).decode()}-----END CERTIFICATE-----\n"
        body = compact({"apiVersion": "0.0.1", "kind": "dsse", "spec": {
            "envelopeHash": {"algorithm": "sha256", "value": hashlib.sha256(compact(envelope).encode()).hexdigest()},
            "payloadHash": {"algorithm": "sha256", "value": hashlib.sha256(payload).hexdigest()},
            "signatures": [{"signature": b64(signature), "verifier": b64(pem.encode())}]}}).encode()
        # Uma árvore de uma folha só: a raiz é a própria entrada.
        root = hashlib.sha256(b"\0" + body).digest()
        note = f"rekor.example.com - 1\n1\n{b64(root)}\n"
        checkpoint = f"{note}\n— rekor.example.com {b64(self.rekor.id[:4] + self.rekor.sign(note.encode()))}\n"
        promise = compact({"body": b64(body), "integratedTime": at, "logID": self.rekor.id.hex(), "logIndex": 0})
        return {"logIndex": "0", "logId": {"keyId": b64(self.rekor.id)}, "kindVersion": {"kind": "dsse", "version": "0.0.1"},
                "integratedTime": str(at), "canonicalizedBody": b64(body),
                "inclusionPromise": {"signedEntryTimestamp": b64(self.rekor.sign(promise.encode()))},
                "inclusionProof": {"logIndex": "0", "rootHash": b64(root), "treeSize": "1", "hashes": [],
                                   "checkpoint": {"envelope": checkpoint}}}

    def sign(self, digest, identity, issuer=ISSUER):
        """O bundle de quem assinou sem chave, como faz o release.yml."""
        key, at = Key(), int(time.time())
        certificate = self._leaf(key, identity, issuer, at)
        envelope, payload, signature = seal(key, digest)
        return {"mediaType": BUNDLE, "dsseEnvelope": envelope, "verificationMaterial": {
            "certificate": {"rawBytes": b64(certificate)},
            "tlogEntries": [self._log_entry(envelope, payload, signature, certificate, at)]}}

    def trusted_root(self):
        start = {"start": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(self.since))}

        def log(key, url):
            return {"baseUrl": url, "hashAlgorithm": "SHA2_256", "logId": {"keyId": b64(key.id)},
                    "publicKey": {"rawBytes": b64(key.public), "keyDetails": "PKIX_ECDSA_P256_SHA_256", "validFor": start}}
        return {"mediaType": "application/vnd.dev.sigstore.trustedroot+json;version=0.1",
                "tlogs": [log(self.rekor, "https://rekor.example.com")],
                "ctlogs": [log(self.certlog, "https://ct.example.com")],
                "certificateAuthorities": [{"subject": {"commonName": "ca de teste"}, "uri": "https://fulcio.example.com",
                                            "certChain": {"certificates": [{"rawBytes": b64(self.root)}]}, "validFor": start}]}

    def tuf_repository(self):
        """Os arquivos do repositório TUF, pelo nome, e o root.json que o inaugura."""
        expires = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(time.time() + 30 * DAY))
        key = {"keytype": "ecdsa", "scheme": "ecdsa-sha2-nistp256", "keyval": {"public": self.tuf.public_pem}}
        keyid = hashlib.sha256(canonical(key)).hexdigest()

        def signed(kind, **fields):
            body = {"_type": kind, "spec_version": "1.0.31", "version": 1, "expires": expires, **fields}
            return json.dumps({"signatures": [{"keyid": keyid, "sig": self.tuf.sign(canonical(body)).hex()}], "signed": body})

        def meta(text):
            return {"version": 1, "length": len(text.encode()), "hashes": {"sha256": hashlib.sha256(text.encode()).hexdigest()}}
        target = json.dumps(self.trusted_root())
        entry = {k: v for k, v in meta(target).items() if k != "version"}
        targets = signed("targets", targets={"trusted_root.json": entry})
        snapshot = signed("snapshot", meta={"targets.json": meta(targets)})
        timestamp = signed("timestamp", meta={"snapshot.json": meta(snapshot)})
        role = {"keyids": [keyid], "threshold": 1}
        root = signed("root", consistent_snapshot=True, keys={keyid: key},
                      roles={r: role for r in ("root", "targets", "snapshot", "timestamp")})
        return {"root.json": root, "1.root.json": root, "timestamp.json": timestamp, "1.snapshot.json": snapshot,
                "1.targets.json": targets, f"targets/{entry['hashes']['sha256']}.trusted_root.json": target}, root


def canonical(value):
    """O JSON canônico do TUF: só a barra e as aspas são escapadas."""
    return compact(value).replace("\\n", "\n").encode()


def seal(key, digest):
    """O envelope DSSE que diz qual conteúdo foi assinado."""
    payload = json.dumps({"_type": "https://in-toto.io/Statement/v1", "predicateType": SIGNED, "predicate": {},
                          "subject": [{"digest": {"sha256": digest.removeprefix("sha256:")}, "annotations": {}}]}).encode()
    kind = "application/vnd.in-toto+json"
    signature = key.sign(f"DSSEv1 {len(kind)} {kind} {len(payload)} ".encode() + payload)
    return {"payload": b64(payload), "payloadType": kind, "signatures": [{"sig": b64(signature)}]}, payload, signature


def sign_with_key(key, digest):
    """O bundle de quem assina com a própria chave, sem registro público."""
    return {"mediaType": BUNDLE, "dsseEnvelope": seal(key, digest)[0],
            "verificationMaterial": {"publicKey": {"hint": b64(key.id)}}}


if __name__ == "__main__":  # para conferir com o cosign: sigstore.py PASTA sha256:… IDENTIDADE
    import sys
    folder, digest, identity = pathlib.Path(sys.argv[1]), sys.argv[2], sys.argv[3]
    fake, own = Sigstore(), Key()
    (folder / "bundle.json").write_text(json.dumps(fake.sign(digest, identity)))
    (folder / "key.json").write_text(json.dumps(sign_with_key(own, digest)))
    (folder / "key.pub").write_text(own.public_pem)
    (folder / "trusted_root.json").write_text(json.dumps(fake.trusted_root()))
