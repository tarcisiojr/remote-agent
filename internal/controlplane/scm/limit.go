package scm

import (
	"cmp"
	"errors"
	"net/http"
	"strconv"
	"time"
)

// maxRetry limita a espera que um servidor pode pedir.
const maxRetry = 2 * time.Hour

// RateError é o limite de uso contado numa resposta de sucesso, como faz a API
// GraphQL do GitHub.
type RateError struct {
	Message string
	Retry   time.Time
}

func (e *RateError) Error() string { return ErrRateLimited.Error() + " (" + e.Message + ")" }

// Is faz errors.Is valer para ErrRateLimited.
func (e *RateError) Is(target error) bool { return target == ErrRateLimited }

// Exhausted diz se a resposta conta que o limite de uso acabou.
func Exhausted(h http.Header) bool {
	return cmp.Or(h.Get("X-RateLimit-Remaining"), h.Get("RateLimit-Remaining")) == "0"
}

// RetryTime lê a hora em que o servidor aceita outro pedido: Retry-After ou, com o
// limite esgotado, a hora em que ele volta. Vazia, o servidor não disse.
func RetryTime(h http.Header, now time.Time) time.Time {
	var at time.Time
	after := h.Get("Retry-After")
	if secs, err := strconv.Atoi(after); err == nil {
		at = now.Add(time.Duration(min(max(secs, 0), int(maxRetry/time.Second))) * time.Second)
	} else if date, err := http.ParseTime(after); err == nil {
		at = date
	} else if Exhausted(h) {
		if unix, err := strconv.ParseInt(cmp.Or(h.Get("X-RateLimit-Reset"), h.Get("RateLimit-Reset")), 10, 64); err == nil {
			at = time.Unix(unix, 0)
		}
	}
	if last := now.Add(maxRetry); at.After(last) {
		return last
	}
	return at
}

// RetryAt é a hora que o servidor pediu em err; vazia, ele não pediu.
func RetryAt(err error) time.Time {
	var h *HTTPError
	var r *RateError
	switch {
	case errors.As(err, &r):
		return r.Retry
	case errors.As(err, &h):
		return h.Retry
	}
	return time.Time{}
}
