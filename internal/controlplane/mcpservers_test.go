package controlplane

import (
	"errors"
	"strings"
	"testing"
)

func TestServidorMCPValido(t *testing.T) {
	ok := MCPServer{
		ProfileRef: ProfileRef{Level: ProfileTeam, TeamID: "web"}, Name: "busca", Auth: MCPHeaders, Description: "Busca na documentação.",
		URL: "https://MCP.example.com:8443/v1/mcp", Headers: []string{"Authorization", "X-Api-Key"}, Tools: []string{"docs.search"},
	}
	if err := ok.Check(); err != nil {
		t.Fatal(err)
	}
	if ok.Holder() != "team:web" || ok.Origin() != "https://mcp.example.com:8443" || ok.Host() != "mcp.example.com" {
		t.Errorf("%q %q %q", ok.Holder(), ok.Origin(), ok.Host())
	}
	if !ok.Allows("docs.search") || ok.Allows("docs.delete") || !(MCPServer{}).Allows("qualquer") {
		t.Error("a lista de ferramentas, e a vazia, que é todas")
	}
	for name, change := range map[string]func(*MCPServer){
		"sem nome":             func(s *MCPServer) { s.Name = "" },
		"nome com espaço":      func(s *MCPServer) { s.Name = "minha busca" },
		"nome longo":           func(s *MCPServer) { s.Name = strings.Repeat("a", 33) },
		"nome da plataforma":   func(s *MCPServer) { s.Name = "remote-agents" },
		"sem descrição":        func(s *MCPServer) { s.Description = " " },
		"descrição em linhas":  func(s *MCPServer) { s.Description = "a\nb" },
		"descrição longa":      func(s *MCPServer) { s.Description = strings.Repeat("a", 301) },
		"http":                 func(s *MCPServer) { s.URL = "http://mcp.example.com" },
		"sem servidor":         func(s *MCPServer) { s.URL = "https:///v1" },
		"que não se lê":        func(s *MCPServer) { s.URL = "https://%zz" },
		"com senha":            func(s *MCPServer) { s.URL = "https://ana:senha@mcp.example.com" },
		"com parâmetro":        func(s *MCPServer) { s.URL = "https://mcp.example.com/?key=1" },
		"com interrogação":     func(s *MCPServer) { s.URL = "https://mcp.example.com/?" },
		"com âncora":           func(s *MCPServer) { s.URL = "https://mcp.example.com/#a" },
		"IP":                   func(s *MCPServer) { s.URL = "https://10.0.0.1/mcp" },
		"IPv6":                 func(s *MCPServer) { s.URL = "https://[::1]/mcp" },
		"curinga":              func(s *MCPServer) { s.URL = "https://.example.com/mcp" },
		"longo":                func(s *MCPServer) { s.URL = "https://mcp.example.com/" + strings.Repeat("a", 1000) },
		"cabeçalho repetido":   func(s *MCPServer) { s.Headers = []string{"X-Key", "x-key"} },
		"cabeçalho Host":       func(s *MCPServer) { s.Headers = []string{"Host"} },
		"cabeçalho da sessão":  func(s *MCPServer) { s.Headers = []string{"Mcp-Session-Id"} },
		"cabeçalho do proxy":   func(s *MCPServer) { s.Headers = []string{"Proxy-Authorization"} },
		"cabeçalho com espaço": func(s *MCPServer) { s.Headers = []string{"X Key"} },
		"cabeçalhos demais":    func(s *MCPServer) { s.Headers = make([]string, 9) },
		"ferramenta inválida":  func(s *MCPServer) { s.Tools = []string{"apagar tudo"} },
		"ferramentas demais":   func(s *MCPServer) { s.Tools = make([]string, 201) },
		"credencial estranha":  func(s *MCPServer) { s.Auth = "basic" },
		"login com cabeçalho":  func(s *MCPServer) { s.Auth = MCPOAuth },
		"permissão sem login":  func(s *MCPServer) { s.Scopes = []string{"ler"} },
		"client sem login":     func(s *MCPServer) { s.ClientID = "acme" },
		"permissão em branco":  func(s *MCPServer) { s.Auth, s.Headers, s.Scopes = MCPOAuth, nil, []string{"ler tudo"} },
		"permissão repetida":   func(s *MCPServer) { s.Auth, s.Headers, s.Scopes = MCPOAuth, nil, []string{"ler", "ler"} },
		"client com espaço":    func(s *MCPServer) { s.Auth, s.Headers, s.ClientID = MCPOAuth, nil, "a b" },
	} {
		s := ok
		change(&s)
		if err := s.Check(); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if bad := (MCPServer{URL: "https://%zz"}); bad.Origin() != "" || bad.Host() != "" {
		t.Error("um endereço que não se lê não é de ninguém")
	}
}

func TestCuidarDosServidoresMCP(t *testing.T) {
	for level, want := range map[ProfileLevel]Action{ProfileOrg: ManageOrgMCP, ProfileTeam: ManageTeamMCP, ProfilePerson: ManageOwnMCP} {
		if got := (ProfileRef{Level: level}).ManageMCP(); got != want {
			t.Errorf("%s: %s", level, got)
		}
		if want == ManageOwnMCP {
			want = DeleteOwnMCP
		}
		if got := (ProfileRef{Level: level}).DeleteMCP(); got != want {
			t.Errorf("apagar em %s: %s", level, got)
		}
	}
}
