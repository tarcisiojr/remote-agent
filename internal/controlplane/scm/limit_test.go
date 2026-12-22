package scm

import (
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"
)

func TestHoraDeTentarDeNovo(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	reset := fmt.Sprint(now.Add(20 * time.Minute).Unix())
	for name, tc := range map[string]struct {
		header map[string]string
		want   time.Duration // zero, o servidor não disse
	}{
		"nada":             {nil, 0},
		"segundos":         {map[string]string{"Retry-After": "90"}, 90 * time.Second},
		"data":             {map[string]string{"Retry-After": now.Add(time.Minute).Format(http.TimeFormat)}, time.Minute},
		"GitHub esgotado":  {map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": reset}, 20 * time.Minute},
		"GitLab esgotado":  {map[string]string{"RateLimit-Remaining": "0", "RateLimit-Reset": reset}, 20 * time.Minute},
		"ainda há limite":  {map[string]string{"X-RateLimit-Remaining": "7", "X-RateLimit-Reset": reset}, 0},
		"hora inválida":    {map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": "x"}, 0},
		"pedido absurdo":   {map[string]string{"Retry-After": "999999999"}, maxRetry},
		"data muito longe": {map[string]string{"Retry-After": now.Add(100 * time.Hour).Format(http.TimeFormat)}, maxRetry},
	} {
		h := http.Header{}
		for k, v := range tc.header {
			h.Set(k, v)
		}
		got := RetryTime(h, now)
		if tc.want == 0 && !got.IsZero() || tc.want != 0 && !got.Equal(now.Add(tc.want)) {
			t.Errorf("%s: %v", name, got)
		}
	}
	for _, err := range []error{&HTTPError{Status: 429, Retry: now}, &RateError{Message: "x", Retry: now}} {
		if wrapped := fmt.Errorf("lendo: %w", err); !RetryAt(wrapped).Equal(now) || !errors.Is(wrapped, ErrRateLimited) {
			t.Errorf("%v", wrapped)
		}
	}
	if !RetryAt(errors.New("outro")).IsZero() {
		t.Error("sem hora")
	}
}
