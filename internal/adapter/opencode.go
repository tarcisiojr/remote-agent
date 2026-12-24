package adapter

// OpenCodeBinary é o executável do OpenCode.
const OpenCodeBinary = "opencode"

// openCode é o OpenCode. Ele lê as ferramentas e as instruções de um arquivo
// de configuração, que o agentd grava ao iniciar (agentd.InstallOpenCode), e
// não retoma conversas pelo id: a tarefa que continua recebe o contexto na
// mensagem.
type openCode struct{}

func (openCode) ID() string                              { return OpenCodeBinary }
func (openCode) Name() string                            { return "OpenCode" }
func (openCode) Binary() string                          { return OpenCodeBinary }
func (openCode) Hosts() []string                         { return []string{"opencode.ai", ".opencode.ai"} }
func (openCode) PromptFlag() string                      { return "--prompt" }
func (openCode) Conversations() bool                     { return false }
func (openCode) TaskOptions(string, string, bool) string { return "" }
func (openCode) ContinueLatest(string) (string, bool)    { return "", false }
func (openCode) Attach(string) string                    { return "" }
func (openCode) WithTools(command, _ string) string      { return command }
func (openCode) LauncherOptions() string                 { return "" }
func (openCode) Env(string, string) map[string]string    { return nil }

// MCPConfig é a chave "mcp" do opencode.json.
func (openCode) MCPConfig(servers []MCPServer) map[string]any {
	out := map[string]any{}
	for _, s := range servers {
		out[s.Name] = map[string]any{"type": "remote", "url": s.URL, "oauth": false, "headers": s.headers("{env:" + s.SessionEnv + "}")}
	}
	return map[string]any{"mcp": map[string]any{"servers": out}}
}

// SkillsDir entra na chave "skills" do opencode.json, que aceita um caminho
// absoluto e vale mais do que as pastas da pessoa e do repositório.
func (openCode) SkillsDir() string { return SharedSkillsDir }

func (openCode) SteeringEnv() []string {
	return []string{"OPENCODE_*", "OPENAI_BASE_URL", "OPENAI_API_BASE"}
}

// LoginEnv é vazia: uma chave de provedor soma os modelos dele, e o login continua.
func (openCode) LoginEnv() []string { return nil }

// LoginFile é vazia: o OpenCode guarda o login na home do container, que nenhuma outra
// sandbox recebe (Env não a leva ao volume).
func (openCode) LoginFile() string                             { return "" }
func (openCode) LoginAccount([]byte) (string, bool)            { return "", false }
func (openCode) SameAccount(known, seen string) (string, bool) { return known, known == seen }
func (openCode) AccountHint() string                           { return "" }
