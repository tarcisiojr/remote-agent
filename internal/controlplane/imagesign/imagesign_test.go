package imagesign

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"strings"
	"testing"
	"time"
)

func newKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	key, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func TestAssinaturaSoValeParaOQueFoiAssinado(t *testing.T) {
	key, other := newKey(t), newKey(t)
	at := time.Date(2026, 12, 22, 9, 30, 15, 999, time.FixedZone("BRT", -3*3600))
	signed, err := Sign(key, New(Statement{Kind: KindBlueprint, ID: "a", Version: 2, Repo: "remote-agents/blueprint-a", Digest: "sha256:x", Source: "f"}, at))
	if err != nil || !Verify(signed, &other.PublicKey, &key.PublicKey) {
		t.Fatalf("assinatura: %v", err)
	}
	// O banco guarda em JSON e pode devolver a data em outro fuso.
	data, _ := json.Marshal(signed)
	var read Signed
	if err := json.Unmarshal(data, &read); err != nil {
		t.Fatal(err)
	}
	read.SignedAt = read.SignedAt.In(time.FixedZone("X", 3600))
	if !Verify(read, &key.PublicKey) {
		t.Fatal("a assinatura precisa sobreviver ao banco")
	}
	for name, change := range map[string]func(*Signed){
		"blueprint":  func(s *Signed) { s.ID = "b" },
		"versão":     func(s *Signed) { s.Version = 3 },
		"tipo":       func(s *Signed) { s.Kind = KindAgent },
		"repo":       func(s *Signed) { s.Repo = "outro" },
		"digest":     func(s *Signed) { s.Digest = "sha256:y" },
		"arquivos":   func(s *Signed) { s.Source = "g" },
		"adoção":     func(s *Signed) { s.Adopted = true },
		"data":       func(s *Signed) { s.SignedAt = s.SignedAt.Add(time.Second) },
		"formato":    func(s *Signed) { s.V = 2 },
		"assinatura": func(s *Signed) { s.Signature = nil },
	} {
		changed := signed
		if change(&changed); Verify(changed, &key.PublicKey) {
			t.Errorf("%s trocado e a assinatura ainda confere", name)
		}
	}
	if Verify(signed, &other.PublicKey) || Verify(signed, nil) || Verify(signed) {
		t.Error("outra chave não confere")
	}
}

func TestChaveVaiEVoltaDoCofre(t *testing.T) {
	key := newKey(t)
	text, err := Encode(key)
	if err != nil {
		t.Fatal(err)
	}
	back, err := Decode(text)
	if err != nil || !back.Equal(key) || !strings.HasPrefix(Fingerprint(&key.PublicKey), "SHA256:") {
		t.Fatalf("chave: %v", err)
	}
	if Fingerprint(&ecdsa.PublicKey{}) != "" {
		t.Error("chave inválida não tem impressão")
	}
	rsaKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	p384, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	for _, k := range []any{rsaKey, p384} {
		der, _ := x509.MarshalPKCS8PrivateKey(k)
		if _, err := Decode(string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))); err == nil {
			t.Error("só ECDSA P-256 serve")
		}
	}
	for _, bad := range []string{"", "texto", "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n"} {
		if _, err := Decode(bad); err == nil {
			t.Errorf("%q deveria falhar", bad)
		}
	}
}
