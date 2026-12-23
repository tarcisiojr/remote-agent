package protocol

import "testing"

func TestOQueAPessoaDigitou(t *testing.T) {
	for in, want := range map[string]struct{ automatic, typed bool }{
		"":                             {false, false},
		"a":                            {false, true},
		"\r":                           {false, true},
		"\x1b[A":                       {false, true}, // seta
		"\x1b":                         {false, true},
		"\x03":                         {false, true},
		"\x1b[200~colado\x1b[201~":     {false, true},
		"\x1b[I":                       {true, false},
		"\x1b[?62;c\x1b[12;40R":        {true, false},
		"\x1b]11;rgb:0000/0000/0000\a": {true, false},
		"\x1b[<64;10;5M":               {false, false}, // roda do mouse
		"\x1b[M` !\x1b[I":              {false, false},
		"\x1b[<0;1;1Mx":                {false, true},
		"\x1b[Irm -rf /\r":             {false, true},
	} {
		if got := AutomaticInput([]byte(in)); got != want.automatic {
			t.Errorf("%q automático: %v", in, got)
		}
		if got := TypedInput([]byte(in)); got != want.typed {
			t.Errorf("%q digitado: %v", in, got)
		}
	}
}

func TestPedidoDeConduzir(t *testing.T) {
	if err := NewDriveTerminal("abc", "s1", "Bia").Validate(); err != nil {
		t.Error(err)
	}
	for _, m := range []ControlMessage{NewDriveTerminal("abc", "A_B", "Bia"), NewDriveTerminal("", "s1", "Bia"), NewDriveTerminal("abc", "s1", "Bia\nSigned-off-by: Ana")} {
		if m.Validate() == nil {
			t.Errorf("aceitou %+v", m)
		}
	}
}
