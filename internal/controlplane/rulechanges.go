package controlplane

import (
	"encoding/json"
	"maps"
	"math"
	"slices"
	"strings"
)

// Este arquivo diz, para a auditoria, o que uma troca de regras mudou e o que ela
// deixou mais aberto.

// RuleChange é a mudança de uma regra. O nome é o do campo na API: "git.protected".
type RuleChange struct {
	Rule, From, To string
	// Loosened diz que a regra ficou mais aberta do que era.
	Loosened bool
}

func (c RuleChange) String() string {
	text := c.Rule + " de " + c.From + " para " + c.To
	if c.Loosened {
		text += " (afrouxou)"
	}
	return text
}

// unset é a regra sem escolha: vale a de cima.
const unset = "herdado"

// OrganizationChanges compara duas políticas da organização.
func OrganizationChanges(from, to TeamPolicy) []RuleChange { return ruleChanges(from, to, false) }

// TeamChanges compara duas políticas de um time. Sem escolha, o time deixa tudo o
// que a organização deixa.
func TeamChanges(from, to TeamPolicy) []RuleChange { return ruleChanges(from, to, true) }

func ruleChanges(from, to TeamPolicy, team bool) []RuleChange {
	before, after := ruleValues(from), ruleValues(to)
	names := maps.Clone(before)
	maps.Copy(names, after)
	var out []RuleChange
	for _, name := range slices.Sorted(maps.Keys(names)) {
		old, now := or(before[name]), or(after[name])
		if old == now {
			continue
		}
		loosens := ruleLoosens[name]
		out = append(out, RuleChange{Rule: name, From: old, To: now, Loosened: loosens != nil && loosens(from, to, team)})
	}
	return out
}

func or(value string) string {
	if value == "" {
		return unset
	}
	return value
}

// ruleValues são as regras escolhidas, pelo nome do campo na API.
func ruleValues(p TeamPolicy) map[string]string {
	data, _ := json.Marshal(p) // só números, textos e listas: não falha
	var tree map[string]json.RawMessage
	_ = json.Unmarshal(data, &tree)
	out := map[string]string{}
	flatten("", tree, out)
	return out
}

func flatten(prefix string, tree map[string]json.RawMessage, out map[string]string) {
	for name, value := range tree {
		var inner map[string]json.RawMessage
		if json.Unmarshal(value, &inner) == nil {
			flatten(prefix+name+".", inner, out)
			continue
		}
		out[prefix+name] = strings.Trim(string(value), `"`)
	}
}

// loosens diz se a troca deixou a regra mais aberta. team diz que a política é de
// um time, em que não escolher é o mais aberto.
type loosens func(from, to TeamPolicy, team bool) bool

// ruleLoosens tem uma entrada para cada campo de TeamPolicy; nil é o que não é
// barreira. Um campo sem entrada falha nos testes.
var ruleLoosens = map[string]loosens{
	"maintainersEdit": switchesOn(func(p TeamPolicy) bool { return p.MaintainersEdit }),
	"noWebhooks":      switchesOn(func(p TeamPolicy) bool { return !p.NoWebhooks }),
	// O time recusa as contas de código; quem as permite é a organização.
	"teamAccounts":        switchesOn(func(p TeamPolicy) bool { return p.TeamAccounts }),
	"teamAccountsAnyRepo": switchesOn(func(p TeamPolicy) bool { return p.TeamAccountsAnyRepo }),
	"noTeamAccounts":      switchesOn(func(p TeamPolicy) bool { return !p.NoTeamAccounts }),
	"personalTokensOff":   switchesOn(func(p TeamPolicy) bool { return !p.PersonalTokensOff }),
	// O time recusa quem só move cartões; quem o permite é a organização.
	"boardMovers":     switchesOn(func(p TeamPolicy) bool { return p.BoardMovers }),
	"noBoardMovers":   switchesOn(func(p TeamPolicy) bool { return !p.NoBoardMovers }),
	"sharing.watch":   switchesOn(func(p TeamPolicy) bool { return EffectiveSharing(p.Sharing).Watch.Value }),
	"sharing.suggest": switchesOn(func(p TeamPolicy) bool { return EffectiveSharing(p.Sharing).Suggest.Value }),
	"sharing.handoff": switchesOn(func(p TeamPolicy) bool { return EffectiveSharing(p.Sharing).Handoff.Value }),
	"sharing.changes": switchesOn(func(p TeamPolicy) bool { return EffectiveSharing(p.Sharing).Changes.Value }),
	"sharing.attachments": func(from, to TeamPolicy, team bool) bool {
		allows := func(p TeamPolicy) bool {
			return p.Sharing.Attachments == nil && team || p.Sharing.Attachments != nil && *p.Sharing.Attachments
		}
		return allows(to) && !allows(from)
	},
	"sharing.preview": func(from, to TeamPolicy, team bool) bool {
		allows := func(p TeamPolicy) bool {
			return p.Sharing.Preview == nil && team || p.Sharing.Preview != nil && *p.Sharing.Preview
		}
		return allows(to) && !allows(from)
	},
	"sharing.chatContent": func(from, to TeamPolicy, team bool) bool {
		allows := func(p TeamPolicy) bool {
			return p.Sharing.ChatContent == nil && team || p.Sharing.ChatContent != nil && *p.Sharing.ChatContent
		}
		return allows(to) && !allows(from)
	},
	"sharing.outsideTeam": func(from, to TeamPolicy, team bool) bool {
		allows := func(p TeamPolicy) bool {
			return p.Sharing.OutsideTeam == nil && team || p.Sharing.OutsideTeam != nil && *p.Sharing.OutsideTeam
		}
		return allows(to) && !allows(from)
	},
	"sharing.maxSeconds": func(from, to TeamPolicy, team bool) bool {
		size := func(p TeamPolicy) int64 {
			if team && p.Sharing.MaxSeconds == nil {
				return math.MaxInt64
			}
			return EffectiveSharing(p.Sharing).MaxSeconds.Value
		}
		return size(to) > size(from)
	},
	// No time, não escolher é deixar o que a organização deixa.
	"sharing.drive": func(from, to TeamPolicy, team bool) bool {
		allows := func(p TeamPolicy) bool {
			return p.Sharing.Drive == nil && team || p.Sharing.Drive != nil && *p.Sharing.Drive
		}
		return allows(to) && !allows(from)
	},
	"sharing.driveSeconds": func(from, to TeamPolicy, team bool) bool {
		size := func(p TeamPolicy) int64 {
			if team && p.Sharing.DriveSeconds == nil {
				return MaxDriveSeconds
			}
			return EffectiveSharing(p.Sharing).DriveSeconds.Value
		}
		return size(to) > size(from)
	},
	"sharing.driveIdleSeconds": func(from, to TeamPolicy, team bool) bool {
		size := func(p TeamPolicy) int64 {
			if team && p.Sharing.DriveIdleSeconds == nil {
				return MaxDriveIdleSeconds
			}
			return EffectiveSharing(p.Sharing).DriveIdleSeconds.Value
		}
		return size(to) > size(from)
	},
	"limits.idleSuspend":   lasts(func(l TeamLimits) *int64 { return l.IdleSuspend }, true),
	"limits.doneSuspend":   lasts(func(l TeamLimits) *int64 { return l.DoneSuspend }, true),
	"limits.doneKeep":      lasts(func(l TeamLimits) *int64 { return l.DoneKeep }, true),
	"limits.keepSuspended": lasts(func(l TeamLimits) *int64 { return l.KeepSuspended }, true),
	"limits.keepOnMax":     lasts(func(l TeamLimits) *int64 { return l.KeepOnMax }, false),
	"limits.agentTokenTTL": lasts(func(l TeamLimits) *int64 { return l.AgentTokenTTL }, false),
	"limits.sizes": func(from, to TeamPolicy, _ bool) bool {
		was, now := from.Limits.Sizes, to.Limits.Sizes // vazio são todos
		return len(was) > 0 && (len(now) == 0 || !contains(was, now))
	},
	// Identificar o agente não barra nada.
	"authorship.commit": nil, "authorship.mergeRequest": nil, "authorship.comment": nil, "authorship.label": nil,
	// O endereço da sessão é o da plataforma, e o repositório pode ser público. O time
	// que não escolhe segue a organização: fica entre os dois.
	"authorship.sessionLink": func(from, to TeamPolicy, team bool) bool {
		rank := func(p TeamPolicy) int {
			switch on := p.Authorship.SessionLink; {
			case on == nil && team:
				return 1
			case on == nil || *on:
				return 2
			}
			return 0
		}
		return rank(to) > rank(from)
	},
	// Cada time passa a poder publicar o endereço e deixar de identificar o agente.
	"authorship.teamsChange": switchesOn(func(p TeamPolicy) bool { return p.Authorship.TeamsChange }),
	"git.protectDefault":     lowers(func(p GitPolicy) Level { return p.ProtectDefault.Value }, func(g GitRules) *Level { return g.ProtectDefault }),
	"git.pushOptions":        lowers(func(p GitPolicy) Level { return p.PushOptions.Value }, func(g GitRules) *Level { return g.PushOptions }),
	"git.protected": func(from, to TeamPolicy, _ bool) bool {
		return !contains(to.Git.Protected, from.Git.Protected)
	},
	"sandbox.docker":        switchesOn(func(p TeamPolicy) bool { return EffectiveSandbox(p.Sandbox, nil).Docker.Value }),
	"sandbox.preview":       switchesOn(func(p TeamPolicy) bool { return EffectiveSandbox(p.Sandbox, nil).Preview.Value }),
	"sandbox.browser":       switchesOn(func(p TeamPolicy) bool { return EffectiveSandbox(p.Sandbox, nil).Browser.Value }),
	"sandbox.teamVariables": switchesOn(func(p TeamPolicy) bool { return EffectiveSandbox(p.Sandbox, nil).TeamVariables.Value }),
	"sandbox.taskVariables": switchesOn(func(p TeamPolicy) bool { return EffectiveSandbox(p.Sandbox, nil).TaskVariables.Value }),
	// Esta protege: desligada, abre. No time, desligar é deixar o que a organização deixa.
	"sandbox.confirmLogin": func(from, to TeamPolicy, team bool) bool {
		asks := func(p TeamPolicy) bool {
			return p.Sandbox.ConfirmLogin == nil && !team || p.Sandbox.ConfirmLogin != nil && *p.Sandbox.ConfirmLogin
		}
		return asks(from) && !asks(to)
	},
	// No time, não escolher é deixar o que a organização deixa.
	"sandbox.publishPrints": func(from, to TeamPolicy, team bool) bool {
		allows := func(p TeamPolicy) bool {
			return p.Sandbox.PublishPrints == nil && team || p.Sandbox.PublishPrints != nil && *p.Sandbox.PublishPrints
		}
		return allows(to) && !allows(from)
	},
	"sandbox.editor": func(from, to TeamPolicy, team bool) bool {
		allows := func(p TeamPolicy) bool {
			return p.Sandbox.Editor == nil && team || p.Sandbox.Editor != nil && *p.Sandbox.Editor
		}
		return allows(to) && !allows(from)
	},
	"sandbox.editorSeconds": widens(func(r SandboxRules) *int64 { return r.EditorSeconds }, func(p SandboxPolicy) Setting { return p.EditorSeconds }),
	"sandbox.webEditor": func(from, to TeamPolicy, team bool) bool {
		allows := func(p TeamPolicy) bool {
			return p.Sandbox.WebEditor == nil && team || p.Sandbox.WebEditor != nil && *p.Sandbox.WebEditor
		}
		return allows(to) && !allows(from)
	},
	"sandbox.webEditorSeconds":  widens(func(r SandboxRules) *int64 { return r.WebEditorSeconds }, func(p SandboxPolicy) Setting { return p.WebEditorSeconds }),
	"sandbox.webEditorMemoryMb": widens(func(r SandboxRules) *int64 { return r.WebEditorMemoryMB }, func(p SandboxPolicy) Setting { return p.WebEditorMemoryMB }),
	// Guardar por mais tempo o que a tela mostrou abre.
	"limits.printKeep": lasts(func(l TeamLimits) *int64 { return l.PrintKeep }, false),
	// No time, não escolher é o mais aberto.
	"blueprints.blockFrom": func(from, to TeamPolicy, team bool) bool {
		rank := func(p TeamPolicy) int {
			if team && p.Blueprints.BlockFrom == nil {
				return SeverityNever.rank()
			}
			return EffectiveBlueprints(p.Blueprints, nil).BlockFrom.Value.rank()
		}
		return rank(to) < rank(from)
	},
	"blueprints.unfixed":    switchesOn(func(p TeamPolicy) bool { return !EffectiveBlueprints(p.Blueprints, nil).Unfixed.Value }),
	"blueprints.unverified": switchesOn(func(p TeamPolicy) bool { return !EffectiveBlueprints(p.Blueprints, nil).Unverified.Value }),
	"review.enabled":        switchesOn(func(p TeamPolicy) bool { return EffectiveReview(p.Review, nil).Enabled.Value }),
	"review.forkLogin": func(from, to TeamPolicy, team bool) bool {
		allows := func(p TeamPolicy) bool {
			return p.Review.ForkLogin == nil && team || p.Review.ForkLogin != nil && *p.Review.ForkLogin
		}
		return allows(to) && !allows(from)
	},
	"review.maxDiffKB":   reviewGrows(func(r ReviewRules) *int64 { return r.MaxDiffKB }, func(p ReviewPolicy) Setting { return p.MaxDiffKB }),
	"review.maxMinutes":  reviewGrows(func(r ReviewRules) *int64 { return r.MaxMinutes }, func(p ReviewPolicy) Setting { return p.MaxMinutes }),
	"review.maxComments": reviewGrows(func(r ReviewRules) *int64 { return r.MaxComments }, func(p ReviewPolicy) Setting { return p.MaxComments }),
	"fix.enabled":        switchesOn(func(p TeamPolicy) bool { return EffectiveFix(p.Fix, nil).Enabled.Value }),
	"fix.pipelineFiles": func(from, to TeamPolicy, team bool) bool {
		allows := func(p TeamPolicy) bool {
			return p.Fix.PipelineFiles == nil && team || p.Fix.PipelineFiles != nil && *p.Fix.PipelineFiles
		}
		return allows(to) && !allows(from)
	},
	"fix.maxAttempts": fixGrows(func(r FixRules) *int64 { return r.MaxAttempts }, func(p FixPolicy) Setting { return p.MaxAttempts }),
	"fix.logKB":       fixGrows(func(r FixRules) *int64 { return r.LogKB }, func(p FixPolicy) Setting { return p.LogKB }),
	// No time, não escolher é deixar o que a organização deixa.
	"recording.enabled": func(from, to TeamPolicy, team bool) bool {
		allows := func(p TeamPolicy) bool {
			return p.Recording.Enabled == nil && team || p.Recording.Enabled != nil && *p.Recording.Enabled
		}
		return allows(to) && !allows(from)
	},
	"recording.keepDays":  recordingGrows(func(r RecordingRules) *int64 { return r.KeepDays }, func(p RecordingPolicy) Setting { return p.KeepDays }),
	"recording.sessionMB": recordingGrows(func(r RecordingRules) *int64 { return r.SessionMB }, func(p RecordingPolicy) Setting { return p.SessionMB }),
	"recording.personMB":  recordingGrows(func(r RecordingRules) *int64 { return r.PersonMB }, func(p RecordingPolicy) Setting { return p.PersonMB }),
	"split.enabled":       switchesOn(func(p TeamPolicy) bool { return EffectiveSplit(p.Split, nil).Enabled.Value }),
	"split.maxParts":      splitGrows(func(r SplitRules) *int64 { return r.MaxParts }, func(p SplitPolicy) Setting { return p.MaxParts }),
	"split.parallel":      splitGrows(func(r SplitRules) *int64 { return r.Parallel }, func(p SplitPolicy) Setting { return p.Parallel }),
	"login.maxSeconds": func(from, to TeamPolicy, _ bool) bool {
		return EffectiveLogin(to.Login).MaxSeconds.Value > EffectiveLogin(from.Login).MaxSeconds.Value
	},
	"login.secondFactor": func(from, to TeamPolicy, _ bool) bool {
		return EffectiveLogin(to.Login).SecondFactor.Value.rank() < EffectiveLogin(from.Login).SecondFactor.Value.rank()
	},
	"login.idleSeconds": func(from, to TeamPolicy, _ bool) bool {
		size := func(p TeamPolicy) int64 {
			if v := EffectiveLogin(p.Login).IdleSeconds.Value; v > 0 {
				return v
			}
			return math.MaxInt64 // não limita
		}
		return size(to) > size(from)
	},
}

// reviewGrows é o limite do revisor que abre ao crescer. No time, não escolher é o maior.
func reviewGrows(chosen func(ReviewRules) *int64, effective func(ReviewPolicy) Setting) loosens {
	return func(from, to TeamPolicy, team bool) bool {
		size := func(p TeamPolicy) int64 {
			if team && chosen(p.Review) == nil {
				return math.MaxInt64
			}
			return effective(EffectiveReview(p.Review, nil)).Value
		}
		return size(to) > size(from)
	}
}

// fixGrows é o limite da correção do CI que abre ao crescer. No time, não escolher é o
// maior.
func fixGrows(chosen func(FixRules) *int64, effective func(FixPolicy) Setting) loosens {
	return func(from, to TeamPolicy, team bool) bool {
		size := func(p TeamPolicy) int64 {
			if team && chosen(p.Fix) == nil {
				return math.MaxInt64
			}
			return effective(EffectiveFix(p.Fix, nil)).Value
		}
		return size(to) > size(from)
	}
}

// recordingGrows é o limite das gravações que abre ao crescer. No time, não escolher é o
// maior.
func recordingGrows(chosen func(RecordingRules) *int64, effective func(RecordingPolicy) Setting) loosens {
	return func(from, to TeamPolicy, team bool) bool {
		size := func(p TeamPolicy) int64 {
			if team && chosen(p.Recording) == nil {
				return math.MaxInt64
			}
			return effective(EffectiveRecording(p.Recording)).Value
		}
		return size(to) > size(from)
	}
}

// splitGrows é o limite das tarefas divididas que abre ao crescer. No time, não escolher é
// o maior.
func splitGrows(chosen func(SplitRules) *int64, effective func(SplitPolicy) Setting) loosens {
	return func(from, to TeamPolicy, team bool) bool {
		size := func(p TeamPolicy) int64 {
			if team && chosen(p.Split) == nil {
				return math.MaxInt64
			}
			return effective(EffectiveSplit(p.Split, nil)).Value
		}
		return size(to) > size(from)
	}
}

func contains(all, some []string) bool {
	return !slices.ContainsFunc(some, func(s string) bool { return !slices.Contains(all, s) })
}

// switchesOn é a regra que abre ao passar a deixar.
func switchesOn(allows func(TeamPolicy) bool) loosens {
	return func(from, to TeamPolicy, _ bool) bool { return allows(to) && !allows(from) }
}

// lasts é o prazo que abre ao crescer. zeroIsNever diz que zero é o maior deles, e
// não uma proibição.
func lasts(value func(TeamLimits) *int64, zeroIsNever bool) loosens {
	size := func(p TeamPolicy) int64 {
		v := value(p.Limits)
		if v == nil || zeroIsNever && *v == 0 {
			return math.MaxInt64
		}
		return *v
	}
	return func(from, to TeamPolicy, _ bool) bool { return size(to) > size(from) }
}

// lowers é o nível que abre ao baixar. Sem escolha, o da organização é o padrão de
// fábrica, e o do time, o mais aberto.
func lowers(effective func(GitPolicy) Level, chosen func(GitRules) *Level) loosens {
	rank := func(p TeamPolicy, team bool) int {
		if team {
			if l := chosen(p.Git); l != nil {
				return l.rank()
			}
			return LevelOff.rank()
		}
		return effective(EffectiveGit(p.Git, nil)).rank()
	}
	return func(from, to TeamPolicy, team bool) bool { return rank(to, team) < rank(from, team) }
}

// widens é o tamanho de uma regra das sandboxes que abre ao crescer. No time, não escolher é deixar
// o que a organização deixa.
func widens(chosen func(SandboxRules) *int64, inForce func(SandboxPolicy) Setting) loosens {
	return func(from, to TeamPolicy, team bool) bool {
		size := func(p TeamPolicy) int64 {
			if team && chosen(p.Sandbox) == nil {
				return math.MaxInt64
			}
			return inForce(EffectiveSandbox(p.Sandbox, nil)).Value
		}
		return size(to) > size(from)
	}
}
