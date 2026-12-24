package controlplane

import (
	"net/url"
	"regexp"
	"slices"
	"strings"

	"remote-agents/internal/adapter"
)

// Nomes que mudam como os programas rodam, ou para onde falam. Quem guarda um deles no
// time mandaria na sandbox de cada membro, com o login dele; na própria, cada um pode.
//
// A lista reduz o risco, e não o acaba: qualquer programa pode ler uma variável que ninguém
// aqui conhece. Por isso vai por família, e uma credencial da família entra em teamAllowed.
var (
	steeringPrefixes = []string{
		// Carregador, shell e terminal.
		"LD_", "DYLD_", "GLIBC_", "GCONV_", "MALLOC_", "BASH_", "ZSH_", "XDG_", "TMUX", "LESS", "DIRENV_",
		// Git, forjas, contêineres e nuvem.
		"GIT_", "SSH_", "GH_", "GLAB_", "DOCKER_", "BUILDKIT_", "BUILDX_", "COMPOSE_", "CONTAINER", "KUBE", "HELM_", "TF_CLI_", "TF_PLUGIN_",
		"AWS_", "CLOUDSDK_",
		// Linguagens e gerenciadores de pacotes.
		"NODE_", "NPM_", "PNPM_", "YARN_", "COREPACK_", "BUN_", "DENO_", "ELECTRON_", "PUPPETEER_", "PLAYWRIGHT_",
		"PYTHON", "PIP_", "PIPX_", "PIPENV_", "UV_", "POETRY_", "CONDA_", "MAMBA_", "VIRTUALENV_",
		"RUBY", "GEM_", "BUNDLE_", "BUNDLER_", "PERL", "PHP", "COMPOSER_", "LUA_",
		"CARGO_", "RUST", "CGO_", "DOTNET_", "CORECLR_", "COR_", "NUGET_", "MSBUILD",
		"MAVEN_", "MVNW_", "GRADLE_", "JDK_", "ERL_", "ELIXIR_", "MIX_", "HEX_",
		"MISE_", "ASDF_", "NVM_", "VOLTA_", "PYENV_", "RBENV_",
		// Compilação e TLS.
		"CMAKE_", "CCACHE_", "SCCACHE_", "OPENSSL_", "SSL_", "CURL_", "GNUTLS_", "KRB5",
	}
	steeringNames = []string{
		"ENV", "SHELL", "SHELLOPTS", "IFS", "PS1", "PS4", "PROMPT_COMMAND", "CDPATH", "FPATH", "ZDOTDIR", "INPUTRC", "TMPDIR", "USER", "LOGNAME", "TERM",
		"EDITOR", "VISUAL", "PAGER", "BROWSER", "MANPAGER", "STARSHIP_CONFIG", "LOCPATH", "NLSPATH", "HOSTALIASES", "RES_OPTIONS",
		"GNUPGHOME", "NETRC", "WGETRC", "REQUESTS_CA_BUNDLE", "BOTO_CONFIG", "AZURE_CONFIG_DIR",
		"GITHUB_API_URL", "GITHUB_SERVER_URL", "GITHUB_GRAPHQL_URL", "GITLAB_API_HOST", "GITLAB_URI",
		"JAVA_TOOL_OPTIONS", "_JAVA_OPTIONS", "SBT_OPTS", "CLASSPATH",
		"GOFLAGS", "GOENV", "GOPATH", "GOROOT", "GOBIN", "GOAUTH", "GOVCS", "GOINSECURE", "GOSUMDB", "GONOSUMDB", "GONOSUMCHECK", "GOTOOLCHAIN", "GOCACHEPROG",
		"MAKEFLAGS", "MAKEFILES", "GNUMAKEFLAGS", "MFLAGS", "CC", "CXX", "CPP", "LD", "AR", "AS", "CFLAGS", "CXXFLAGS", "LDFLAGS",
	}
	// teamAllowed são as credenciais das famílias acima, e o que é só um dado.
	teamAllowed = []string{
		"GH_TOKEN", "GH_ENTERPRISE_TOKEN", "GLAB_TOKEN", "DOCKER_USERNAME", "DOCKER_PASSWORD",
		"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_REGION", "AWS_DEFAULT_REGION", "CLOUDSDK_AUTH_ACCESS_TOKEN",
		"NODE_ENV", "NODE_AUTH_TOKEN", "NPM_TOKEN", "NPM_AUTH_TOKEN", "YARN_NPM_AUTH_TOKEN", "DENO_DEPLOY_TOKEN",
		"UV_PUBLISH_TOKEN", "GEM_HOST_API_KEY", "COMPOSER_AUTH", "CARGO_REGISTRY_TOKEN", "RUST_LOG", "NUGET_API_KEY", "NUGET_AUTH_TOKEN", "HEX_API_KEY",
	}
)

// ValidTeamEnvName informa se o nome serve a uma variável de time: é mais restrito que
// ValidEnvName, e inclui o que cada agente declara em SteeringEnv e LoginEnv.
func ValidTeamEnvName(name string) bool {
	starts := func(p string) bool { return strings.HasPrefix(name, p) }
	if !ValidEnvName(name) {
		return false
	}
	if !slices.Contains(teamAllowed, name) && (slices.Contains(steeringNames, name) || slices.ContainsFunc(steeringPrefixes, starts)) {
		return false
	}
	return !slices.ContainsFunc(adapter.All(), func(a adapter.Adapter) bool {
		return slices.Contains(a.LoginEnv(), name) || slices.ContainsFunc(a.SteeringEnv(), func(p string) bool {
			prefix, any := strings.CutSuffix(p, "*")
			return any && starts(prefix) || p == name
		})
	})
}

var (
	secretName = regexp.MustCompile(`(^|_)(TOKEN|SECRET|PASSWORD|PASSWD|PASS|PWD|KEY|APIKEY|CREDENTIALS?|AUTH|DSN|WEBHOOK)(_|$)`)
	wordRun    = regexp.MustCompile(`[A-Za-z0-9]{8,}`)
)

// SecretName diz se o nome é o de uma variável que costuma ser secreta.
func SecretName(name string) bool { return secretName.MatchString(name) }

// secretVariable diz se o valor parece um segredo: pelo nome da variável, pelo formato de
// uma credencial conhecida, por trazer uma senha na URL ou por ter um trecho que mistura
// letras e números como só um gerado faz.
func secretVariable(name, value string) bool {
	if secretName.MatchString(name) || LooksLikeSecret(value) {
		return true
	}
	if u, err := url.Parse(value); err == nil && u.User != nil {
		if _, has := u.User.Password(); has {
			return true
		}
	}
	return slices.ContainsFunc(wordRun.FindAllString(value, -1), looksGenerated)
}

// looksGenerated conta as trocas entre minúscula, maiúscula e número: "postgres15" e
// "backgroundColor" têm até duas.
func looksGenerated(word string) bool {
	kind := func(c byte) int {
		switch {
		case c <= '9':
			return 0
		case c <= 'Z':
			return 1
		}
		return 2
	}
	turns := 0
	for i := 1; i < len(word); i++ {
		if kind(word[i]) != kind(word[i-1]) {
			turns++
		}
	}
	return turns >= 3
}
