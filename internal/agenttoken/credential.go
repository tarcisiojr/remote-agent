package agenttoken

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	"remote-agents/internal/protocol"
)

// A credencial de renovação é um segredo sorteado que só serve para pedir tokens
// de uma sandbox. Cada uso a troca por outra, com o número seguinte.
//
// Formato: r1.<sandboxID>.<número>.<segredo>.<assinatura>
//
// Quem decide se ela vale é o hash guardado no control plane. A assinatura só diz
// que ela foi emitida aqui um dia: separa a reutilização de uma credencial antiga
// de um valor inventado, com que qualquer um poderia derrubar a sandbox dos outros.

// maxGeneration deixa folga para o número seguinte sempre caber.
const maxGeneration = 1 << 53

// NewCredential sorteia a credencial de número generation da sandbox.
func (k Keys) NewCredential(sandboxID string, generation int64) (string, error) {
	if err := k.Check(); err != nil {
		return "", err
	}
	if !protocol.ValidID(sandboxID) {
		return "", fmt.Errorf("%w: id de sandbox %q", ErrInvalid, sandboxID)
	}
	secret := make([]byte, 32)
	_, _ = rand.Read(secret) // não falha: sem entropia, o Go encerra o processo
	payload := strings.Join([]string{"r1", sandboxID, strconv.FormatInt(generation, 10), base64.RawURLEncoding.EncodeToString(secret)}, ".")
	return payload + "." + sign(k.Current, payload), nil
}

// ParseCredential lê de quem a credencial diz ser, sem conferir nada.
func ParseCredential(credential string) (sandboxID string, generation int64, ok bool) {
	parts := strings.Split(credential, ".")
	if len(parts) != 5 || parts[0] != "r1" || !protocol.ValidID(parts[1]) {
		return "", 0, false
	}
	generation, err := strconv.ParseInt(parts[2], 10, 64)
	return parts[1], generation, err == nil && generation > 0 && generation <= maxGeneration
}

// Genuine diz se a credencial, já lida por ParseCredential, foi emitida com uma
// das chaves. Não diz se ela ainda vale.
func (k Keys) Genuine(credential string) bool {
	payload, signature := cutLast(credential)
	return k.signed(payload, signature, func([]byte) bool { return true })
}

// HashCredential é a forma em que a credencial é guardada. O segredo tem 256 bits
// sorteados: um hash simples basta.
func HashCredential(credential string) string {
	sum := sha256.Sum256([]byte(credential))
	return hex.EncodeToString(sum[:])
}
