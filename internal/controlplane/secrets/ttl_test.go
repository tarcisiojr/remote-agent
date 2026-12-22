package secrets

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestValidadeDoToken(t *testing.T) {
	for body, want := range map[string]struct {
		left    time.Duration
		expires bool
		fails   bool
	}{
		`{"data":{"ttl":3600,"expire_time":"2030-01-01T00:00:00Z"}}`: {time.Hour, true, false},
		`{"data":{"ttl":0,"expire_time":null}}`:                      {0, false, false},
		`{}`:                                                         {0, false, true},
		`{`:                                                          {0, false, true},
	} {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/auth/token/lookup-self" || r.Header.Get("X-Vault-Token") != "tok" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_, _ = io.WriteString(w, body)
		}))
		left, expires, err := NewVault(ts.URL, "tok").TokenTTL(context.Background())
		if left != want.left || expires != want.expires || (err != nil) != want.fails {
			t.Errorf("%s: %s %v %v", body, left, expires, err)
		}
		ts.Close()
	}
}
