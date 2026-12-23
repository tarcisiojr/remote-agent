package protocol

import (
	"errors"
	"strings"
	"testing"
)

func TestConferenciaDasVariaveis(t *testing.T) {
	for name, c := range map[string]struct {
		values map[string]string
		ok     bool
	}{
		"nenhuma":        {map[string]string{}, true},
		"válidas":        {map[string]string{"A": "1", "VAZIA": ""}, true},
		"sem a chave":    {nil, false},
		"nome com shell": {map[string]string{"A;rm": "segredo"}, false},
		"valor grande":   {map[string]string{"A": strings.Repeat("s", MaxEnvValue+1)}, false},
	} {
		err := Variables{Values: c.values}.Check()
		if (err == nil) != c.ok || err != nil && (!errors.Is(err, ErrInvalidMessage) || strings.Contains(err.Error(), "s"+"egredo")) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
