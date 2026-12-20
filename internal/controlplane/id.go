package controlplane

import (
	"crypto/rand"
	"strings"
)

// NewID sorteia um identificador com o prefixo do tipo, como "sbx-k3f9...".
// São 128 bits: não dá para adivinhar nem percorrer os de outras pessoas, e ele
// não conta quantos existem nem quando foi criado. A posse continua conferida em
// toda rota. Só usa letras minúsculas e números, para servir de nome no Kubernetes.
func NewID(prefix string) string { return prefix + strings.ToLower(rand.Text()) }
