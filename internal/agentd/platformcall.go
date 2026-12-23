package agentd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"remote-agents/internal/tlsconf"
)

// errNotServed é a resposta de um Relay ou control plane que não conhece o pedido.
var errNotServed = errors.New("a plataforma não atende este pedido")

// platformRoute é uma rota da plataforma que o agentd chama com o token da sandbox.
type platformRoute struct {
	RelayURL, RelayCA string
	Identity          *Identity
	Path              string
	// Max é o tamanho aceito da resposta.
	Max int64
	// What é o que se pede, para os erros: "o perfil".
	What string
}

// call faz o pedido e devolve o corpo. Os erros não trazem o que a plataforma respondeu.
func (p platformRoute) call(ctx context.Context, method string, body any) ([]byte, error) {
	u, err := relayHTTPURL(p.RelayURL)
	if err != nil {
		return nil, err
	}
	var sent io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		sent = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.JoinPath(p.Path).String(), sent)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+p.Identity.Token())
	req.Header.Set("Content-Type", "application/json")
	transport, err := tlsconf.Transport(p.RelayCA)
	if err != nil {
		return nil, err
	}
	defer transport.CloseIdleConnections()
	resp, err := (&http.Client{Transport: transport}).Do(req)
	if err != nil {
		return nil, fmt.Errorf("falando com a plataforma: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, p.Max+1))
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		p.Identity.Refused()
		return nil, errors.New("a plataforma recusou o token ao pedir " + p.What)
	case resp.StatusCode == http.StatusNotFound:
		return nil, errNotServed
	case resp.StatusCode >= http.StatusMultipleChoices:
		return nil, fmt.Errorf("a plataforma respondeu %d ao pedir %s", resp.StatusCode, p.What)
	case err != nil:
		return nil, fmt.Errorf("recebendo %s: %w", p.What, err)
	case int64(len(data)) > p.Max:
		return nil, errors.New(p.What + " passa do tamanho aceito")
	}
	return data, nil
}
