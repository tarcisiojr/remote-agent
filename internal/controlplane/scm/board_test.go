package scm

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestColunas(t *testing.T) {
	if !SameColumn(" em Revisão ", "Em revisão") || SameColumn("Todo", "Doing") {
		t.Fatal("SameColumn deveria ignorar maiúsculas e espaços nas pontas")
	}
	list := AddColumn(AddColumn(AddColumn(nil, "Todo"), "todo"), "Doing")
	if strings.Join(list, ",") != "Todo,Doing" {
		t.Fatalf("AddColumn não deveria repetir: %v", list)
	}
	if msg := (&ColumnError{Column: "X"}).Error(); !strings.Contains(msg, "não tem colunas") {
		t.Fatalf("sem colunas: %s", msg)
	}
	if msg := (&ColumnError{Column: "X", Available: list}).Error(); msg != `a coluna "X" não existe; as colunas são: Todo, Doing` {
		t.Fatalf("com colunas: %s", msg)
	}
}

func TestHTTPError(t *testing.T) {
	denied := fmt.Errorf("ao comentar: %w", &HTTPError{Server: "GitHub", Status: http.StatusForbidden, Message: "sem acesso"})
	if !errors.Is(denied, ErrUnauthorized) || StatusOf(denied) != 403 || !strings.Contains(denied.Error(), "GitHub respondeu 403: sem acesso") {
		t.Fatalf("403: %v", denied)
	}
	other := &HTTPError{Server: "GitLab", Status: http.StatusConflict, Message: "já existe"}
	if errors.Is(other, ErrUnauthorized) || other.Error() != "GitLab respondeu 409: já existe" {
		t.Fatalf("409: %v", other)
	}
	if StatusOf(errors.New("rede")) != 0 || StatusOf(nil) != 0 {
		t.Fatal("erro sem resposta não tem código")
	}
}

func TestRegistry(t *testing.T) {
	r := Registry{{ID: GitLab, BaseURL: "https://git.empresa.com", PublicURL: "https://gitlab.com"}, {ID: GitHub}}
	if p, ok := r.ByID(GitHub); !ok || p.ID != GitHub {
		t.Fatal("ByID deveria achar o GitHub")
	}
	if _, ok := r.ByID("bitbucket"); ok {
		t.Fatal("servidor desconhecido")
	}
	gl := r[0]
	if !gl.Hosts("https://gitlab.com/g/p.git") || !gl.Hosts("https://git.empresa.com/g/p") || gl.Hosts("https://github.com/g/p") {
		t.Fatal("Hosts deveria aceitar o endereço sugerido e o público")
	}
	if !(IssueEvent{Labels: []string{"Agente"}}).HasLabel("agente") || (IssueEvent{}).HasLabel("agente") {
		t.Fatal("HasLabel")
	}
}

func TestLimiteDeUso(t *testing.T) {
	for status, want := range map[int]bool{http.StatusTooManyRequests: true, http.StatusForbidden: true, http.StatusConflict: false} {
		if err := (&HTTPError{Status: status, Message: "API rate limit exceeded"}); errors.Is(err, ErrRateLimited) != want {
			t.Errorf("%d: %v", status, !want)
		}
	}
	if errors.Is(&HTTPError{Status: http.StatusForbidden, Message: "sem acesso"}, ErrRateLimited) {
		t.Error("um 403 comum não é limite de uso")
	}
}
