package controlplane

// Rules são as regras de TeamPolicy em vigor num recurso, com a origem de cada
// valor. Os tempos e tamanhos dependem também de Limits: ver EffectivePolicy.
type Rules struct {
	// MaintainersEdit deixa os maintainers mudarem e executarem o que é dos colegas.
	MaintainersEdit Toggle `json:"maintainersEdit"`
	// Webhooks deixa o que é do time sair pelos webhooks, se a organização os ligou.
	Webhooks Toggle `json:"webhooks"`
	// Authorship é o que aparece no git do que o agente faz.
	Authorship AuthorshipPolicy `json:"authorship"`
	// Git é onde as sandboxes publicam código.
	Git GitPolicy `json:"git"`
	// Sandbox é o que as sandboxes podem ter.
	Sandbox SandboxPolicy `json:"sandbox"`
	// TeamAccounts são as contas de código do time.
	TeamAccounts TeamAccountPolicy `json:"teamAccounts"`
	// PersonalTokens deixa as pessoas conectarem contas de código com token pessoal.
	PersonalTokens Toggle `json:"personalTokens"`
	// BoardMovers deixa um gatilho obedecer a quem só move cartões no quadro do git.
	BoardMovers Toggle `json:"boardMovers"`
	// Sharing é o que se pode compartilhar das sessões.
	Sharing SharingPolicy `json:"sharing"`
	// Blueprints é o que impede a imagem de um blueprint ou de um agente.
	Blueprints BlueprintPolicy `json:"blueprints"`
	// Review é o que o revisor de código pode fazer.
	Review ReviewPolicy `json:"review"`
	// Fix é o que a correção do CI pode fazer.
	Fix FixPolicy `json:"fix"`
	// Recording é a gravação das sessões.
	Recording RecordingPolicy `json:"recording"`
	// Split é o que se pode ao dividir uma tarefa entre agentes.
	Split SplitPolicy `json:"split"`
	// Login é por quanto tempo vale um login no navegador. O time não o muda.
	Login LoginPolicy `json:"login"`
}

// EffectiveRules junta a organização e o time, que só restringe. É o único lugar
// que decide o que vale: quem impõe uma regra pergunta aqui. team nil é um recurso
// pessoal. A autoria é a exceção: identifica, não barra, e a organização pode
// deixar o time mudá-la.
func EffectiveRules(org TeamPolicy, team *TeamPolicy) Rules {
	if team == nil {
		team = &TeamPolicy{MaintainersEdit: true}
	}
	return Rules{
		MaintainersEdit: onlyOff(switched(org.MaintainersEdit, false), &team.MaintainersEdit),
		Webhooks:        onlyOff(switched(!org.NoWebhooks, true), new(!team.NoWebhooks)),
		Authorship:      EffectiveAuthorship(org.Authorship, &team.Authorship),
		Git:             EffectiveGit(org.Git, &team.Git),
		Sandbox:         EffectiveSandbox(org.Sandbox, &team.Sandbox),
		TeamAccounts:    effectiveTeamAccounts(org, *team),
		PersonalTokens:  switched(!org.PersonalTokensOff, true),
		BoardMovers:     onlyOff(switched(org.BoardMovers, false), new(!team.NoBoardMovers)),
		Sharing:         EffectiveSharing(org.Sharing, team.Sharing),
		Blueprints:      EffectiveBlueprints(org.Blueprints, &team.Blueprints),
		Review:          EffectiveReview(org.Review, &team.Review),
		Fix:             EffectiveFix(org.Fix, &team.Fix),
		Recording:       EffectiveRecording(org.Recording, team.Recording),
		Split:           EffectiveSplit(org.Split, &team.Split),
		Login:           EffectiveLogin(org.Login),
	}
}

// switched é a escolha da organização numa opção sem "ausente": o valor igual ao
// padrão é o padrão.
func switched(value, standard bool) Toggle {
	if value == standard {
		return Toggle{value, FromInstallation}
	}
	return Toggle{value, FromOrganization}
}
