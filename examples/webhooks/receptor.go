// Receptor de webhooks da plataforma, só com a biblioteca padrão.
//
//	WEBHOOK_SECRET=whsec_... go run receptor.go
package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

type event struct {
	ID   string          `json:"id"`
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

// handle é o seu código. Um erro faz a plataforma enviar de novo mais tarde.
func handle(e event) error {
	log.Println("recebido", e.ID, e.Type)
	return nil
}

// verify confere o horário e a assinatura. body é o corpo exato que chegou: ler
// o JSON e escrevê-lo de novo muda os bytes, e a assinatura não bate mais.
func verify(secret string, h http.Header, body []byte) error {
	id, timestamp := h.Get("webhook-id"), h.Get("webhook-timestamp")
	seconds, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil || time.Since(time.Unix(seconds, 0)).Abs() > 5*time.Minute {
		return errors.New("horário fora da janela de 5 minutos")
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	if err != nil || len(key) == 0 {
		return errors.New("WEBHOOK_SECRET inválido")
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + timestamp + "."))
	mac.Write(body)
	want := "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
	// Durante a troca do segredo vêm duas assinaturas: basta uma bater.
	for got := range strings.FieldsSeq(h.Get("webhook-signature")) {
		if hmac.Equal([]byte(got), []byte(want)) {
			return nil
		}
	}
	return errors.New("assinatura inválida")
}

func main() {
	secret := os.Getenv("WEBHOOK_SECRET")
	// Os eventos já tratados: a mesma entrega pode chegar mais de uma vez. Com
	// mais de uma cópia deste programa, guarde-os num banco.
	var seen sync.Map

	http.HandleFunc("POST /", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if err == nil {
			err = verify(secret, r.Header, body)
		}
		var e event
		if err == nil {
			err = json.Unmarshal(body, &e)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		if _, repeated := seen.LoadOrStore(e.ID, true); !repeated {
			if err := handle(e); err != nil {
				seen.Delete(e.ID)
				http.Error(w, "tente de novo", http.StatusInternalServerError)
				return
			}
		}
		w.WriteHeader(http.StatusNoContent)
	})

	addr := os.Getenv("ADDR")
	if addr == "" {
		addr = "127.0.0.1:8000"
	}
	log.Println("ouvindo em", addr)
	log.Fatal(http.ListenAndServe(addr, nil))
}
