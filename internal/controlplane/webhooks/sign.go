package webhooks

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"strconv"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/ids"
)

// A assinatura segue o Standard Webhooks (https://www.standardwebhooks.com): há
// biblioteca pronta em várias linguagens para quem recebe.

// SecretPrefix começa todo segredo de webhook, para que um detector de segredos
// o reconheça num texto.
const SecretPrefix = "whsec_"

const secretSize = 32

func newSecret() string {
	return SecretPrefix + base64.StdEncoding.EncodeToString(ids.Bytes(secretSize))
}

// sign assina uma entrega: HMAC-SHA256 do id, do horário e do corpo.
func sign(secret, id string, at time.Time, body string) (string, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, SecretPrefix))
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + strconv.FormatInt(at.Unix(), 10) + "." + body))
	return "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil)), nil
}

// signatures é o cabeçalho com uma assinatura por segredo em vigor. Durante a
// troca são duas, e quem recebe aceita a que conhecer.
func signatures(secret cp.WebhookSecret, id string, at time.Time, body string) (string, error) {
	valid := []string{secret.Current}
	if secret.Previous != "" && at.Before(secret.PreviousUntil) {
		valid = append(valid, secret.Previous)
	}
	out := make([]string, len(valid))
	for i, s := range valid {
		signature, err := sign(s, id, at, body)
		if err != nil {
			return "", err
		}
		out[i] = signature
	}
	return strings.Join(out, " "), nil
}
