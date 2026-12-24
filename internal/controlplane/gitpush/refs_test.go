package gitpush

import (
	"errors"
	"strings"
	"testing"
)

func TestFiltrarBranches(t *testing.T) {
	const head = "# service=git-upload-pack\n"
	caps := "\x00multi_ack symref=HEAD:refs/heads/main"
	keep := func(ref string) bool { return !strings.Contains(ref, "agent/") }
	for name, c := range map[string]struct{ in, want string }{
		"tira os outros": {
			pkt(head) + "0000" + pkt(a+" HEAD"+caps+"\n") + pkt(b+" refs/heads/agent/x\n") + pkt(a+" refs/heads/main\n") + "0000",
			pkt(head) + "0000" + pkt(a+" HEAD"+caps+"\n") + pkt(a+" refs/heads/main\n") + "0000",
		},
		"as capacidades passam à primeira que fica": {
			pkt(head) + "0000" + pkt(b+" refs/heads/agent/x"+caps+"\n") + pkt(a+" refs/heads/main\n") + "0000",
			pkt(head) + "0000" + pkt(a+" refs/heads/main"+caps+"\n") + "0000",
		},
		"nenhuma fica": {
			pkt(head) + "0000" + pkt(b+" refs/heads/agent/x"+caps+"\n") + "0000",
			pkt(head) + "0000" + pkt(zero+" capabilities^{}"+caps+"\n") + "0000",
		},
		"repositório vazio": {
			pkt(head) + "0000" + pkt(zero+" capabilities^{}"+caps+"\n") + "0000",
			pkt(head) + "0000" + pkt(zero+" capabilities^{}"+caps+"\n") + "0000",
		},
		"clone raso no servidor": {
			pkt(head) + "0000" + pkt(a+" refs/heads/main"+caps+"\n") + pkt("shallow "+a) + "0000",
			pkt(head) + "0000" + pkt(a+" refs/heads/main"+caps+"\n") + pkt("shallow "+a) + "0000",
		},
	} {
		if got, err := FilterRefs(strings.NewReader(c.in), keep); err != nil || string(got) != c.want {
			t.Errorf("%s: %v\n%q\nqueria\n%q", name, err, got, c.want)
		}
	}
	for name, in := range map[string]string{
		"versão 2":        pkt(head) + "0000" + pkt("version 2\n") + pkt("ls-refs\n") + "0000",
		"versão 2 direta": pkt("version 2\n") + pkt("ls-refs\n") + "0000",
		"cortada":         pkt(head) + "0000" + pkt(a + " refs/heads/main\n")[:20],
		"resto curto":     pkt(head) + "000",
		"tamanho errado":  "0001",
		"não é git":       "<html>",
		"seções demais":   pkt(head) + "0000" + pkt(a+" refs/heads/main\n") + "0000" + pkt(b+" refs/heads/agent/x\n") + "0000",
	} {
		if got, err := FilterRefs(strings.NewReader(in), keep); !errors.Is(err, ErrRefs) {
			t.Errorf("%s passou: %q %v", name, got, err)
		}
	}
}
