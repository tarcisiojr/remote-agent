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
		// Com o formato de uma resposta, e texto da pessoa dentro.
		"\x1bP1\rgit push\r\x1b\\": {false, true},
		"\x1bP>|git push\r\x1b\\":  {false, true},
		"\x1bP1$rgit push\r\x1b\\": {false, true},
		"\x1bP1git push\x1b\\":     {false, true},
		"\x1b[1n":                  {false, true},
		"\x1b[?1;2;3n":             {false, true},
		"\x1b[?2y":                 {false, true},
		"\x1b]52;c;Z2l0\a":         {false, true},
		"\x1b]11;1;rgb:0/0/0\a":    {false, true},
		"\x1b]11;rgb:1\a":          {false, true},
		"\x1bP>|xterm.js(5.5.0)\x1b\\\x1b[0n\x1b[?2026;2$y":         {true, false},
		"\x1bP1$r0m\x1b\\\x1b[8;40;120t\x1b]4;1;rgb:ff/00/00\x1b\\": {true, false},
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

func TestSoOEnter(t *testing.T) {
	for in, want := range map[string]bool{"\r": true, "\n": true, "\x1bOM": true, "\x1b[13u": true, "\x1b[13;1:1u": true, "": false, "a": false, "ls\r": false, "\x1b[200~\r\x1b[201~": false} {
		if EnterInput([]byte(in)) != want {
			t.Errorf("%q: esperado %v", in, want)
		}
	}
}
