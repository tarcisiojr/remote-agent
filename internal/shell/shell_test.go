package shell

import "testing"

func TestArgumentoNaoViraComando(t *testing.T) {
	if got := Quote("it's; rm -rf ~"); got != `'it'\''s; rm -rf ~'` {
		t.Fatalf("Quote: %s", got)
	}
	if got := WithMessage("claude", "olá 'você'\n\tC:\\x\r"); got != `claude $'olá \'você\'\n\tC:\\x\r'` {
		t.Fatalf("WithMessage: %s", got)
	}
}
