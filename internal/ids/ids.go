// Package ids gera os identificadores aleatórios da plataforma. crypto/rand não
// falha (encerra o programa), por isso nenhuma função devolve erro.
package ids

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
)

// Bytes sorteia n bytes.
func Bytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

// Hex sorteia n bytes e os devolve em hexadecimal (2n caracteres).
func Hex(n int) string { return hex.EncodeToString(Bytes(n)) }

// Mark sorteia o nome da marca que cerca um texto de terceiros entregue a um agente: o texto
// não tem como adivinhá-lo para fechá-la.
func Mark(name string) string { return name + "-" + Hex(8) }

// New sorteia um identificador com o prefixo do tipo, como "sbx-k3f9...".
// São 128 bits: não dá para adivinhar nem percorrer os de outras pessoas, e ele
// não conta quantos existem nem quando foi criado. A posse continua conferida em
// toda rota. Só usa letras minúsculas e números, para servir de nome no Kubernetes.
func New(prefix string) string { return prefix + strings.ToLower(rand.Text()) }

// UUID sorteia um UUID versão 4.
func UUID() string { return FormatUUID([16]byte(Bytes(16))) }

// FormatUUID escreve b como UUID versão 4. Com bytes fixos, o resultado é
// sempre o mesmo.
func FormatUUID(b [16]byte) string {
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}
