package secrets

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// TokenTTL diz por quanto tempo o token do cofre ainda vale; expires é falso
// num token que não vence.
func (v *Vault) TokenTTL(ctx context.Context) (left time.Duration, expires bool, err error) {
	var out struct {
		Data *struct {
			TTL        int64   `json:"ttl"`
			ExpireTime *string `json:"expire_time"`
		} `json:"data"`
	}
	if _, err := v.do(ctx, http.MethodGet, v.base+"/v1/auth/token/lookup-self", nil, &out); err != nil {
		return 0, false, fmt.Errorf("consultando a validade do token do cofre: %w", err)
	}
	if out.Data == nil {
		return 0, false, errors.New("o cofre não informou a validade do token")
	}
	return time.Duration(out.Data.TTL) * time.Second, out.Data.ExpireTime != nil, nil
}
