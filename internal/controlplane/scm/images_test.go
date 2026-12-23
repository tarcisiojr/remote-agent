package scm

import "testing"

func TestAudienciaMaisAberta(t *testing.T) {
	for i, a := range audiences {
		for j, read := range audiences {
			if a.Wider(read) != (i > j) {
				t.Errorf("%s mais aberta que %s: %v", a, read, a.Wider(read))
			}
		}
		if !a.Wider("") || !a.Wider("outra") || !Audience("outra").Wider(a) || a.Who() == "" {
			t.Errorf("%s: na dúvida, é mais aberta", a)
		}
	}
}
