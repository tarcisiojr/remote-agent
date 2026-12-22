// Package imagesign assina e confere as imagens que a instalação constrói. Quem
// constrói e quem usa é o mesmo control plane: basta uma chave dele, guardada no
// cofre, e a biblioteca padrão. O pacote não conhece o domínio nem guarda nada.
package imagesign

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"time"
)

// Tipos de imagem assinada.
const (
	KindBlueprint = "blueprint"
	KindAgent     = "agent"
	// KindExternal é a escolha de uma imagem pronta, que não foi construída aqui: a
	// assinatura vale para o nome dela, e não há digest.
	KindExternal = "external"
)

const statementVersion = 1

// Statement é o que a assinatura garante. A de uma imagem não serve para outra
// versão nem para outro blueprint.
type Statement struct {
	V       int    `json:"v"`
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Version int    `json:"version"`
	// Repo é o nome da imagem sem o servidor, que muda quando o registry muda.
	Repo   string `json:"repo"`
	Digest string `json:"digest"`
	// Source é o SHA-256 dos arquivos da versão.
	Source string `json:"source"`
	// Adopted diz que a imagem já existia quando as assinaturas começaram.
	Adopted  bool      `json:"adopted"`
	SignedAt time.Time `json:"signedAt"`
}

// Signed é uma declaração com a assinatura. Sem cofre não há chave, e Signature
// fica vazia: resta o digest.
type Signed struct {
	Statement
	// Key é a impressão digital da chave pública.
	Key       string `json:"key,omitempty"`
	Signature []byte `json:"signature,omitempty"`
}

// New prepara a declaração, na forma em que ela é assinada e guardada.
func New(s Statement, at time.Time) Statement {
	s.V, s.SignedAt = statementVersion, at.UTC().Truncate(time.Second)
	return s
}

// canonical é o texto assinado: a ordem dos campos é a do tipo.
func (s Statement) canonical() [sha256.Size]byte {
	s.SignedAt = s.SignedAt.UTC()
	data, _ := json.Marshal(s) // só textos, números e uma data: não falha
	return sha256.Sum256(data)
}

// Generate cria uma chave.
func Generate() (*ecdsa.PrivateKey, error) { return ecdsa.GenerateKey(elliptic.P256(), rand.Reader) }

// Fingerprint identifica a chave pública, para a tela e para achar a chave certa.
func Fingerprint(key *ecdsa.PublicKey) string {
	der, err := x509.MarshalPKIXPublicKey(key)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(der)
	return "SHA256:" + hex.EncodeToString(sum[:])
}

// Sign assina a declaração.
func Sign(key *ecdsa.PrivateKey, s Statement) (Signed, error) {
	sum := s.canonical()
	sig, err := ecdsa.SignASN1(rand.Reader, key, sum[:])
	return Signed{Statement: s, Key: Fingerprint(&key.PublicKey), Signature: sig}, err
}

// Verify diz se a assinatura é de uma destas chaves.
func Verify(s Signed, keys ...*ecdsa.PublicKey) bool {
	if s.V != statementVersion || len(s.Signature) == 0 {
		return false
	}
	sum := s.canonical()
	for _, key := range keys {
		if key != nil && ecdsa.VerifyASN1(key, sum[:], s.Signature) {
			return true
		}
	}
	return false
}

// Encode põe a chave privada em PEM, para o cofre.
func Encode(key *ecdsa.PrivateKey) (string, error) {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), err
}

// Decode lê a chave que Encode escreveu.
func Decode(text string) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(text))
	if block == nil {
		return nil, errors.New("a chave de assinatura das imagens está ilegível no cofre")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("a chave de assinatura das imagens está ilegível no cofre")
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, errors.New("a chave de assinatura das imagens no cofre não é ECDSA P-256")
	}
	return key, nil
}
