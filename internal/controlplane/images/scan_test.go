package images_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/images"
	"remote-agents/internal/controlplane/provider"
)

func flaw(id, pkg, fixed, severity string) provider.Vulnerability {
	return provider.Vulnerability{ID: id, Package: pkg, Version: "1.0", Fixed: fixed, Severity: severity}
}

var (
	critical = flaw("CVE-2099-0002", "lodash", "2.0", "CRITICAL")
	inBase   = flaw("CVE-2099-0001", "tmux", "9.0", "CRITICAL")
	unfixed  = flaw("CVE-2099-0003", "curl", "", "HIGH")
)

// scanned é env com um verificador: own é o que ele acha nas imagens construídas, e a
// base tem inBase.
func scanned(t *testing.T) (e *env, own *[]provider.Vulnerability) {
	t.Helper()
	e, own = setup(t), &[]provider.Vulnerability{}
	e.prov.Push("img:dev", cptest.DigestOf("base"))
	e.prov.DBAt = func() (time.Time, error) { return e.now.Add(-time.Hour), nil }
	e.prov.Scan = func(ref string) ([]provider.Vulnerability, error) {
		if strings.HasPrefix(ref, "img:dev@") {
			return []provider.Vulnerability{inBase}, nil
		}
		return append([]provider.Vulnerability{inBase}, *own...), nil
	}
	return e, own
}

func (e *env) policy(t *testing.T, rules cp.BlueprintRules) {
	t.Helper()
	org, err := e.Store.Organization(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	org.Policy.Blueprints = rules
	if err := e.Store.SetOrganization(t.Context(), org); err != nil {
		t.Fatal(err)
	}
}

// routines dá uma volta nas duas rotinas.
func (e *env) routines(t *testing.T) {
	t.Helper()
	ctx := t.Context()
	if err := errors.Join(e.Images.UpdateDB(ctx), e.Images.ScanDue(ctx), e.Images.ExpireExceptions(ctx), e.Images.Settle(ctx)); err != nil {
		t.Fatal(err)
	}
}

func (e *env) detail(t *testing.T, id string) blueprints.Detail {
	t.Helper()
	d, err := e.Blueprints.Detail(t.Context(), e.Admin, id)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func (e *env) audited(t *testing.T, action string) (out []string) {
	t.Helper()
	list, err := e.Store.PageAudit(t.Context(), cp.PageQuery{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range list {
		if a.Action == action {
			out = append(out, a.Detail)
		}
	}
	return out
}

func (e *env) scans(ref string) (n int) {
	for _, call := range e.prov.Calls {
		if strings.HasPrefix(call, "scan "+ref) {
			n++
		}
	}
	return n
}

func (e *env) except(t *testing.T, req images.ExceptionRequest) cp.ImageException {
	t.Helper()
	if req.Reason == "" {
		req.Reason = "o caminho não é usado aqui"
	}
	if req.Days == 0 {
		req.Days = 30
	}
	got, err := e.Images.CreateException(t.Context(), e.Admin, req)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// Uma falha crítica com correção impede a versão; a anterior continua valendo, e a
// exceção libera a nova na hora, até vencer.
func TestImpedidaAteAExcecao(t *testing.T) {
	e, own := scanned(t)
	if v := e.build(t, bp); v.Status != cp.VersionReady {
		t.Fatalf("só com o que vem da base: %+v", v)
	}
	first := e.detail(t, bp).ImageUse().Image
	*own = []provider.Vulnerability{critical, unfixed}
	if v := e.build(t, bp); v.Status != cp.VersionBlocked {
		t.Fatalf("com uma falha crítica: %+v", v)
	}
	d := e.detail(t, bp)
	check := d.Versions[0].Check
	if d.Version != 1 || d.Image != first || check.Status != cp.ScanDone || check.Blocking != 1 || check.Own.Critical != 1 || check.Own.High != 1 || check.Base.Critical != 1 ||
		!strings.Contains(check.BlockedReason, "1 falha crítica") || check.SignedAt == nil || check.Digest == "" {
		t.Fatalf("a anterior vale e a nova diz por quê: v%d %+v", d.Version, check)
	}
	if err := e.create(t, bp); err != nil {
		t.Fatalf("a anterior abre sandboxes: %v", err)
	}
	if got := e.audited(t, "blueprint.blocked"); len(got) != 1 || !strings.Contains(got[0], "versão 2") {
		t.Fatalf("auditoria: %v", got)
	}
	found, err := e.Blueprints.Findings(t.Context(), e.Admin, bp, 2)
	if err != nil || len(found) != 3 || found[0].Group != cp.FindingBase || found[0].Blocking || !found[1].Blocking || found[2].Blocking {
		t.Fatalf("falhas: %+v %v", found, err)
	}

	e.except(t, images.ExceptionRequest{Scope: cp.ExceptionBlueprint, TargetID: bp, Kind: cp.ExceptionVulnerability, VulnID: critical.ID, Package: critical.Package})
	if d = e.detail(t, bp); d.Version != 2 || d.Check.Excepted.Critical != 1 || d.Check.BlockedReason != "" {
		t.Fatalf("com a exceção, a versão 2 vale: %d %+v", d.Version, d.Check)
	}
	if err := e.create(t, bp); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.AddDate(0, 0, 30)
	e.routines(t) // verifica de novo, com a exceção vencida
	e.refused(t, bp, cp.ImageBlocked)
	if blocked, err := e.Blueprints.Blocked(t.Context(), []cp.Blueprint{e.detail(t, bp).Blueprint}); err != nil || blocked[bp] == "" {
		t.Fatalf("a lista diz que ele não abre sandboxes: %v %v", blocked, err)
	}
	if got := e.audited(t, "image_exception.expire"); len(got) != 1 {
		t.Fatalf("vencida uma vez: %v", got)
	}
}

// A regra muda o que vale com o que já foi verificado, sem verificar de novo.
func TestRegraReavaliaSemVerificarDeNovo(t *testing.T) {
	e, own := scanned(t)
	*own = []provider.Vulnerability{critical, unfixed}
	e.policy(t, cp.BlueprintRules{BlockFrom: new(cp.SeverityNever)})
	if v := e.build(t, bp); v.Status != cp.VersionReady {
		t.Fatalf("só avisando: %+v", v)
	}
	if check := e.detail(t, bp).Check; check.Status != cp.ScanPending || check.Reason == "" {
		t.Fatalf("a verificação vem depois, e até lá não se diz que está tudo bem: %+v", check)
	}
	e.routines(t)
	before := e.scans("")
	if err := e.create(t, bp); err != nil {
		t.Fatalf("só avisando, abre: %v", err)
	}
	e.policy(t, cp.BlueprintRules{})
	e.refused(t, bp, cp.ImageBlocked)

	if v := e.build(t, bp); v.Status != cp.VersionBlocked {
		t.Fatalf("com a regra: %+v", v)
	}
	scans := e.scans("")
	e.policy(t, cp.BlueprintRules{BlockFrom: new(cp.SeverityNever)})
	e.routines(t)
	if d := e.detail(t, bp); d.Version != 2 || e.scans("") != scans || scans != before+1 {
		t.Fatalf("afrouxar libera a impedida, sem verificar de novo: v%d, %d verificações", d.Version, e.scans(""))
	}
	if got := e.audited(t, "blueprint.unblocked"); len(got) != 1 {
		t.Fatalf("auditoria: %v", got)
	}

	// O time só aperta: a falha alta sem correção conta para ele.
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Admin: cp.TeamMember})
	if err := e.Store.SetOrganization(t.Context(), cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Blueprints: cp.BlueprintRules{BlockFrom: new(cp.SeverityNever)}}}); err != nil {
		t.Fatal(err)
	}
	team, _ := e.Store.GetTeam(t.Context(), "web")
	team.Policy.Blueprints = cp.BlueprintRules{BlockFrom: new(cp.SeverityHigh), Unfixed: new(true)}
	if err := e.Store.UpdateTeam(t.Context(), team); err != nil {
		t.Fatal(err)
	}
	_, err := e.Svc.CreateSandbox(t.Context(), e.Admin, cp.CreateSandboxRequest{Blueprint: bp, TeamID: "web"})
	var refusal *cp.ImageError
	if !errors.As(err, &refusal) || !strings.Contains(refusal.Message, "1 falha crítica e 1 alta") {
		t.Fatalf("no time: %v", err)
	}
	if err := e.create(t, bp); err != nil {
		t.Fatalf("fora dele: %v", err)
	}
}

// Nenhuma tentativa que não terminou vira "sem falhas", e só impede quem escolheu
// impedir o que não se verificou.
func TestNaoVerificadaNuncaEOk(t *testing.T) {
	timeout := fmt.Errorf("esperando: %w", context.DeadlineExceeded)
	for name, c := range map[string]struct {
		fail   func(*env)
		reason string
	}{
		"sem verificador": {func(e *env) { e.prov.NoScanner = true }, cp.ScanNoScanner},
		"sem base":        {func(e *env) { e.prov.DBAt = func() (time.Time, error) { return time.Time{}, provider.ErrNoScanDB } }, cp.ScanNoDB},
		"base com 8 dias": {func(e *env) { e.prov.DBAt = func() (time.Time, error) { return e.now.AddDate(0, 0, -8), nil } }, cp.ScanOldDB},
		"tempo":           {func(e *env) { e.prov.DBAt = func() (time.Time, error) { return time.Time{}, timeout } }, cp.ScanTimeout},
		"saída inválida": {func(e *env) {
			e.prov.DBAt = func() (time.Time, error) { return time.Time{}, errors.New("lixo da imagem") }
		}, cp.ScanFailed},
		"Docker antigo": {func(e *env) {
			e.prov.DBAt = func() (time.Time, error) { return time.Time{}, provider.ErrScanUnsupported }
		}, cp.ScanUnsupported},
		"sem pacotes": {func(e *env) {
			e.prov.DBAt = func() (time.Time, error) { return time.Time{}, provider.ErrScanNothing }
		}, cp.ScanNothing},
		"imagem sumiu": {func(e *env) { e.prov.DBAt = func() (time.Time, error) { return time.Time{}, provider.ErrNotFound } }, cp.ScanMissing},
	} {
		t.Run(name, func(t *testing.T) {
			e, _ := scanned(t)
			c.fail(e)
			if v := e.build(t, bp); v.Status != cp.VersionReady {
				t.Fatalf("de fábrica, não verificada só avisa: %+v", v)
			}
			check := e.detail(t, bp).Check
			if check.Status != cp.ScanUnverified || check.Reason != cp.ScanReasons[c.reason] {
				t.Fatalf("situação: %+v", check)
			}
			e.policy(t, cp.BlueprintRules{Unverified: new(true)})
			e.refused(t, bp, cp.ImageUnverified)
			if v := e.build(t, bp); v.Status != cp.VersionBlocked {
				t.Fatalf("com a regra, a versão nova é impedida: %+v", v)
			}
			e.except(t, images.ExceptionRequest{Scope: cp.ExceptionBlueprint, TargetID: bp, Kind: cp.ExceptionUnverified})
			if d := e.detail(t, bp); d.Version != 2 {
				t.Fatalf("com a exceção: v%d", d.Version)
			}
		})
	}
}

// Uma falha publicada depois avisa na hora e só impede uma semana depois.
func TestFalhaNovaDaUmaSemana(t *testing.T) {
	e, own := scanned(t)
	notes := &notifier{}
	e.Svc.UseNotifier(notes, "")
	e.build(t, bp)
	copied, err := e.Blueprints.Duplicate(t.Context(), e.Admin, bp)
	if err != nil {
		t.Fatal(err)
	}
	e.build(t, copied.ID)
	*own = []provider.Vulnerability{critical}
	e.now = e.now.AddDate(0, 0, 7)
	e.routines(t)
	d := e.detail(t, copied.ID)
	if d.Check.BlocksAt == nil || !d.Check.BlocksAt.Equal(e.now.AddDate(0, 0, 7)) || d.Check.BlockedReason != "" {
		t.Fatalf("avisa com data: %+v", d.Check)
	}
	e.Svc.Wait()
	if got := notes.texts(); len(got) != 1 || !strings.Contains(got[0], copied.ID) {
		t.Fatalf("avisos: %v", got)
	}
	if err := e.create(t, copied.ID); err != nil {
		t.Fatalf("na semana, abre: %v", err)
	}
	e.now = e.now.AddDate(0, 0, 7)
	e.refused(t, copied.ID, cp.ImageBlocked)

	// A mesma falha, que já não tinha correção, também dá prazo quando ela sai.
	*own = []provider.Vulnerability{flaw("CVE-2099-0009", "zlib", "", "CRITICAL")}
	if v := e.build(t, copied.ID); v.Status != cp.VersionReady {
		t.Fatalf("sem correção: %+v", v)
	}
	(*own)[0].Fixed = "3.0"
	e.now = e.now.AddDate(0, 0, 7)
	e.routines(t)
	if d := e.detail(t, copied.ID); d.Check.BlocksAt == nil || d.Check.Blocking != 0 {
		t.Fatalf("com a correção: %+v", d.Check)
	}
}

type notifier struct{ sent chan string }

func (n *notifier) Notify(_ context.Context, _, text string) error {
	if n.sent == nil {
		n.sent = make(chan string, 10)
	}
	n.sent <- text
	return nil
}

func (n *notifier) texts() (out []string) {
	for len(n.sent) > 0 {
		out = append(out, <-n.sent)
	}
	return out
}

// Um resultado bom resiste a tentativas que falham por três semanas, e nem depois
// disso o que ele achou deixa de contar.
func TestResultadoEnvelhece(t *testing.T) {
	e, own := scanned(t)
	*own = []provider.Vulnerability{critical}
	e.policy(t, cp.BlueprintRules{BlockFrom: new(cp.SeverityNever)})
	e.build(t, bp)
	e.routines(t)
	e.prov.DBAt = func() (time.Time, error) { return time.Time{}, errors.New("caiu") }
	for range 3 {
		e.now = e.now.AddDate(0, 0, 7)
		e.offline(t)
		if check := e.detail(t, bp).Check; check.Status != cp.ScanDone || check.Reason != cp.ScanReasons[cp.ScanFailed] || check.Own.Critical != 1 {
			t.Fatalf("vale o anterior, e se diz que a tentativa falhou: %+v", check)
		}
	}
	e.now = e.now.Add(time.Minute)
	if check := e.detail(t, bp).Check; check.Status != cp.ScanUnverified || check.Reason != cp.ScanReasons[cp.ScanOld] || check.Own.Critical != 1 {
		t.Fatalf("depois de 21 dias: %+v", check)
	}
	e.policy(t, cp.BlueprintRules{})
	e.refused(t, bp, cp.ImageBlocked)
}

// offline dá a volta com a base fora do ar, que é um erro da rotina.
func (e *env) offline(t *testing.T) {
	t.Helper()
	_ = e.Images.UpdateDB(t.Context())
	if err := e.Images.ScanDue(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// Quem pede verifica de novo antes da semana, com um intervalo entre os pedidos.
func TestPedidoDeVerificarDeNovo(t *testing.T) {
	e, own := scanned(t)
	ctx := t.Context()
	e.build(t, bp)
	*own = []provider.Vulnerability{critical}
	if err := e.Blueprints.Scan(ctx, e.Admin, bp, 1); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("logo depois: %v", err)
	}
	e.now = e.now.Add(time.Hour)
	if err := e.Blueprints.Scan(ctx, e.Admin, bp, 1); err != nil {
		t.Fatal(err)
	}
	if err := e.Blueprints.Scan(ctx, e.Admin, bp, 1); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("já na fila: %v", err)
	}
	e.routines(t)
	if check := e.detail(t, bp).Check; check.Own.Critical != 1 || !check.ScannedAt.Equal(e.now) {
		t.Fatalf("verificada de novo: %+v", check)
	}
	for name, err := range map[string]error{
		"a da plataforma":      e.Blueprints.Scan(ctx, e.Admin, bp, 0),
		"de outra pessoa":      e.Blueprints.Scan(ctx, e.Bia, bp, 1),
		"de um que não há":     e.Blueprints.Scan(ctx, e.Admin, "nada", 1),
		"de versão que não há": e.Blueprints.Scan(ctx, e.Admin, bp, 7),
	} {
		if err == nil {
			t.Errorf("%s: aceitou", name)
		}
	}
	e.prov.NoScanner, e.now = true, e.now.Add(time.Hour)
	if err := e.Blueprints.Scan(ctx, e.Admin, bp, 1); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("sem verificador: %v", err)
	}
}

// Um reinício no meio da verificação não perde a versão: a rotina termina.
func TestReinicioNaoPerdeAVersao(t *testing.T) {
	for want, found := range map[string][]provider.Vulnerability{cp.VersionReady: nil, cp.VersionBlocked: {critical}} {
		e, own := scanned(t)
		*own = found
		e.build(t, bp)
		// Como se o processo tivesse parado antes de verificar.
		v := e.version(t, bp)
		if _, err := e.Store.SetVersionStatus(t.Context(), bp, 1, v.Status, cp.VersionScanning); err != nil {
			t.Fatal(err)
		}
		if err := e.Store.DeleteImageScan(t.Context(), v.Proof.Digest); err != nil {
			t.Fatal(err)
		}
		if err := e.Images.Settle(t.Context()); err != nil {
			t.Fatal(err)
		}
		if v := e.version(t, bp); v.Status != cp.VersionScanning {
			t.Fatalf("sem resultado, ela espera: %s", v.Status)
		}
		if _, _, err := e.Blueprints.Update(t.Context(), e.Admin, bp, blueprints.UpdateRequest{Devcontainer: file, Dockerfile: "FROM img:dev", BaseVersion: 1}); !errors.Is(err, cp.ErrConflict) {
			t.Fatalf("salvar outra durante a verificação: %v", err)
		}
		e.routines(t)
		if v := e.version(t, bp); v.Status != want {
			t.Fatalf("esperava %s: %s", want, v.Status)
		}
	}
}

// Uma imagem pronta não foi construída aqui: não se verifica, e a escolha dela só é
// impedida por quem impede o que não se verificou.
func TestImagemProntaNaoSeVerifica(t *testing.T) {
	e, _ := scanned(t)
	save := func(base int) (cp.BlueprintVersion, []string) {
		t.Helper()
		v, warnings, err := e.Blueprints.Update(t.Context(), e.Admin, bp, blueprints.UpdateRequest{Devcontainer: `{"name":"Dev","image":"debian:12"}`, BaseVersion: base})
		if err != nil {
			t.Fatal(err)
		}
		return v, warnings
	}
	if v, _ := save(0); v.Status != cp.VersionReady {
		t.Fatalf("de fábrica: %+v", v)
	}
	if check := e.detail(t, bp).Check; check.Reason != cp.ScanReasons[cp.ScanExternal] {
		t.Fatalf("situação: %+v", check)
	}
	e.policy(t, cp.BlueprintRules{Unverified: new(true)})
	if v, warnings := save(1); v.Status != cp.VersionBlocked || !slices.ContainsFunc(warnings, func(w string) bool { return strings.Contains(w, "impedida") }) {
		t.Fatalf("impedida, com aviso: %+v %v", v, warnings)
	}
}

func TestExcecoes(t *testing.T) {
	e, _ := scanned(t)
	ctx := t.Context()
	good := images.ExceptionRequest{Scope: cp.ExceptionBlueprint, TargetID: bp, Kind: cp.ExceptionVulnerability, VulnID: "CVE-1", Package: "p", Reason: "não é alcançável", Days: 30}
	for name, change := range map[string]func(*images.ExceptionRequest){
		"sem alvo":                 func(r *images.ExceptionRequest) { r.TargetID = "" },
		"alvo que não existe":      func(r *images.ExceptionRequest) { r.TargetID = "nada" },
		"agente que não existe":    func(r *images.ExceptionRequest) { r.Scope = cp.ExceptionAgent },
		"alcance desconhecido":     func(r *images.ExceptionRequest) { r.Scope = "tudo" },
		"tipo desconhecido":        func(r *images.ExceptionRequest) { r.Kind = "tudo" },
		"sem a falha":              func(r *images.ExceptionRequest) { r.VulnID = "" },
		"motivo curto":             func(r *images.ExceptionRequest) { r.Reason = "porque " },
		"motivo enorme":            func(r *images.ExceptionRequest) { r.Reason = strings.Repeat("a", 501) },
		"sem prazo":                func(r *images.ExceptionRequest) { r.Days = 0 },
		"mais de 90 dias":          func(r *images.ExceptionRequest) { r.Days = 91 },
		"não verificada com falha": func(r *images.ExceptionRequest) { r.Kind = cp.ExceptionUnverified },
		"não verificada na organização": func(r *images.ExceptionRequest) {
			*r = images.ExceptionRequest{Scope: cp.ExceptionOrganization, Kind: cp.ExceptionUnverified, Reason: r.Reason, Days: 1}
		},
	} {
		req := good
		change(&req)
		if _, err := e.Images.CreateException(ctx, e.Admin, req); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := e.Images.CreateException(ctx, e.Ana, good); !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("quem não administra: %v", err)
	}
	got := e.except(t, good)
	hidden, err := e.Blueprints.Duplicate(ctx, e.Admin, bp)
	if err != nil {
		t.Fatal(err)
	}
	secret := good
	secret.TargetID = hidden.ID
	e.except(t, secret)
	if list, err := e.Images.Exceptions(ctx, e.Admin); err != nil || len(list) != 2 {
		t.Fatalf("quem administra vê todas: %+v %v", list, err)
	}
	if err := e.Images.RevokeException(ctx, e.Ana, got.ID); !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("revogar sem administrar: %v", err)
	}
	if err := e.Images.RevokeException(ctx, e.Admin, got.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.Images.RevokeException(ctx, e.Admin, got.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("de novo: %v", err)
	}
	if len(e.audited(t, "image_exception.create")) != 2 || len(e.audited(t, "image_exception.revoke")) != 1 {
		t.Fatal("faltou auditoria")
	}

	// O autor é avisado uma vez, uma semana antes.
	notes := &notifier{sent: make(chan string, 10)}
	e.Svc.UseNotifier(notes, "")
	for i, want := range []int{0, 1, 0} {
		e.now = e.now.AddDate(0, 0, []int{22, 1, 1}[i])
		e.routines(t)
		e.Svc.Wait()
		if got := len(notes.texts()); got != want {
			t.Fatalf("na volta %d, %d avisos", i, got)
		}
	}
}

// Um agente impedido não troca o que já valia, e a exceção pode ser só dele.
func TestAgenteImpedido(t *testing.T) {
	e, own := scanned(t)
	saved, err := e.Svc.SaveAgent(t.Context(), e.Admin, cp.Agent{ID: "acme", Name: "Acme", Args: []string{"acme"}, Prompt: cp.PromptArgument, Install: "RUN true"}, true)
	if err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	list, _ := e.Store.CustomAgents(t.Context())
	a := list[0]
	*own = []provider.Vulnerability{critical}
	saved.Install += "\nRUN acme --upgrade"
	if _, err := e.Svc.SaveAgent(t.Context(), e.Admin, saved, false); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	list, err = e.Store.CustomAgents(t.Context())
	if err != nil || list[0].Build != cp.AgentFailed || !strings.Contains(list[0].BuildLog, "1 falha crítica ("+critical.ID+" em "+critical.Package+")") || list[0].Image == "" || list[0].Proof.Digest != a.Proof.Digest {
		t.Fatalf("a instalação falha e a anterior vale: %+v %v", list, err)
	}
	e.now = e.now.AddDate(0, 0, 8)
	e.routines(t) // a que vale ganhou a falha: começa a semana
	e.now = e.now.AddDate(0, 0, 8)
	var refusal *cp.ImageError
	rules, _ := e.Svc.PolicyFor(t.Context(), "")
	if _, err := e.Images.Resolve(t.Context(), list[0].ImageUse(), rules.Rules); !errors.As(err, &refusal) || !strings.Contains(refusal.Message, "do agente acme") {
		t.Fatalf("a recusa diz qual agente: %v", err)
	}
	e.except(t, images.ExceptionRequest{Scope: cp.ExceptionAgent, TargetID: "acme", Kind: cp.ExceptionVulnerability, VulnID: critical.ID, Package: critical.Package})
	if _, err := e.Images.Resolve(t.Context(), list[0].ImageUse(), rules.Rules); err != nil {
		t.Fatalf("com a exceção: %v", err)
	}
}

// A base de falhas é conferida a cada seis horas; a falha tenta de novo, cada vez
// mais tarde, e não esquece a que existe.
func TestBaseDeFalhas(t *testing.T) {
	e, _ := scanned(t)
	ctx := t.Context()
	status := func() images.Security {
		t.Helper()
		s, err := e.Images.Security(ctx, e.Admin)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	if s := status(); !s.Scanner || s.DBAt != nil || s.SigningKey == "" || s.Base.Status != cp.ScanPending {
		t.Fatalf("antes: %+v", s)
	}
	e.routines(t)
	if s := status(); s.DBAt == nil || s.DBOld || s.DBError != "" || s.Base.Base.Critical != 1 || s.Base.BlockedReason != "" {
		t.Fatalf("depois: %+v", s)
	}
	updates := func() (n int) {
		for _, c := range e.prov.Calls {
			if c == "update-db" {
				n++
			}
		}
		return n
	}
	e.routines(t)
	if n := updates(); n != 1 {
		t.Fatalf("dentro das seis horas: %d", n)
	}
	e.prov.DBAt = func() (time.Time, error) {
		return time.Time{}, errors.New("https://user:senha@registry.example.com recusou")
	}
	e.now = e.now.Add(6 * time.Hour)
	for i, wait := range []time.Duration{5 * time.Minute, 10 * time.Minute, 20 * time.Minute} {
		if err := e.Images.UpdateDB(ctx); err == nil {
			t.Fatal("a rotina conta a falha")
		}
		e.now = e.now.Add(wait - time.Second)
		if err := e.Images.UpdateDB(ctx); err != nil || updates() != i+2 {
			t.Fatalf("antes de %v: %v, %d tentativas", wait, err, updates())
		}
		e.now = e.now.Add(time.Second)
	}
	if s := status(); s.DBAt == nil || s.DBTriedAt == nil || s.DBError == "" || strings.Contains(s.DBError, "senha") {
		t.Fatalf("a falha aparece sem detalhes: %+v", s)
	}
	e.now = e.now.AddDate(0, 0, 8)
	if !status().DBOld {
		t.Fatal("com 8 dias, é antiga")
	}
	if _, err := e.Images.Security(ctx, e.Ana); !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("só quem administra: %v", err)
	}

	// Com a base de volta, o que ficou sem verificar por causa dela é tentado na hora.
	e.prov.DBAt = func() (time.Time, error) { return time.Time{}, provider.ErrNoScanDB }
	e.build(t, bp)
	e.prov.DBAt = func() (time.Time, error) { return e.now, nil }
	e.now = e.now.Add(6 * time.Hour)
	e.routines(t)
	if check := e.detail(t, bp).Check; check.Status != cp.ScanDone {
		t.Fatalf("com a base de volta: %+v", check)
	}
}

// As imagens do navegador e do editor vêm da instalação: as falhas delas aparecem e não as impedem.
func TestFalhasDasImagensDaInstalacaoAparecem(t *testing.T) {
	for name, c := range map[string]struct {
		config cp.Config
		use    func(string) cp.ImageUse
		shown  func(images.Security) *cp.ImageView
	}{
		"navegador": {cp.Config{BrowserImage: "remote-agents/extra:1"}, cp.BrowserImageUse, func(s images.Security) *cp.ImageView { return s.Browser }},
		"editor":    {cp.Config{WebEditorImage: "remote-agents/extra:1"}, cp.WebEditorImageUse, func(s images.Security) *cp.ImageView { return s.WebEditor }},
	} {
		t.Run(name, func(t *testing.T) {
			e, _ := scanned(t)
			view := func() *cp.ImageView {
				t.Helper()
				s, err := e.Images.Security(t.Context(), e.Admin)
				if err != nil {
					t.Fatal(err)
				}
				return c.shown(s)
			}
			if v := view(); v != nil {
				t.Fatalf("sem a imagem, não há o que mostrar: %+v", v)
			}
			digest := cptest.DigestOf(name)
			e.prov.Push("remote-agents/extra:1", digest)
			e.Images.AgentImages = c.config.PlatformImages()
			if v := view(); v == nil || v.Status != cp.ScanPending {
				t.Fatalf("antes de verificar: %+v", v)
			}
			e.routines(t)
			v := view()
			if v == nil || v.Digest != digest || v.Status != cp.ScanDone || v.Base.Critical == 0 || v.BlockedReason != "" {
				t.Fatalf("depois: %+v", v)
			}
			if image, err := e.Images.Resolve(t.Context(), c.use("remote-agents/extra:1"), cp.Rules{}); err != nil || image != "remote-agents/extra:1" {
				t.Errorf("as falhas não impedem o uso: %q %v", image, err)
			}
		})
	}
}

// No Kubernetes, a imagem de que os blueprints partem só é verificável pela cópia que
// o build deixa no registry.
func TestBasePelaCopiaDoBuild(t *testing.T) {
	e, _ := scanned(t)
	ctx, digest := t.Context(), cptest.DigestOf("copia")
	e.prov.Push("img:dev", "")
	e.prov.Push("remote-agents/base:x", digest)
	if err := errors.Join(e.Images.KeepBase(ctx, "", ""), e.Images.KeepBase(ctx, "registry.example.com/remote-agents/base:x", digest), e.Images.KeepBase(ctx, "registry.example.com/remote-agents/base:x", digest)); err != nil {
		t.Fatal(err)
	}
	e.routines(t)
	if n := e.scans("remote-agents/base:x@" + digest); n != 1 {
		t.Fatalf("a cópia é verificada uma vez: %d", n)
	}
	scans, _ := e.Store.ImageScans(ctx)
	if len(scans) != 1 || scans[0].Base != cp.SandboxBase || scans[0].Status != cp.ScanDone {
		t.Fatalf("resultado: %+v", scans)
	}
}

// O resultado de uma imagem que ninguém guarda mais sai do banco.
func TestResultadoSemDonoSai(t *testing.T) {
	e, _ := scanned(t)
	e.build(t, bp)
	if err := e.Blueprints.Restore(t.Context(), e.Admin, bp); err != nil {
		t.Fatal(err)
	}
	count := func() int { list, _ := e.Store.ImageScans(t.Context()); return len(list) }
	e.routines(t)
	if count() != 2 {
		t.Fatalf("no primeiro dia fica: %d", count())
	}
	e.now = e.now.AddDate(0, 0, 2)
	e.routines(t)
	if count() != 1 {
		t.Fatalf("só a da plataforma fica: %d", count())
	}
}

// Uma falha do banco nunca libera uma imagem.
func TestBancoForaDoArNaVerificacao(t *testing.T) {
	e, own := scanned(t)
	e.build(t, bp)
	*own = []provider.Vulnerability{critical}
	e.build(t, bp)
	ctx := t.Context()
	current := e.detail(t, bp).ImageUse()
	e.now = e.now.AddDate(0, 0, 8)
	for _, method := range []string{"ImageScans", "ImageExceptions", "ListBlueprints", "ImageVersions", "CustomAgents", "ListTeams"} {
		e.db.Fail(method)
		if err := errors.Join(e.Images.ScanDue(ctx), e.Images.Settle(ctx)); err == nil {
			t.Errorf("%s: a rotina não contou a falha", method)
		}
		if _, err := e.Images.Resolve(ctx, current, cp.EffectiveRules(cp.TeamPolicy{}, nil)); err == nil && slices.Contains([]string{"ImageScans", "ImageExceptions"}, method) {
			t.Errorf("%s: abriu sem conferir", method)
		}
		if v := e.version(t, bp); v.Status != cp.VersionBlocked {
			t.Errorf("%s: %s", method, v.Status)
		}
	}
	for _, method := range []string{"ImageFindings", "SaveImageScan"} {
		e.now = e.now.AddDate(0, 0, 8)
		e.db.Fail(method)
		if err := e.Images.ScanDue(ctx); err == nil {
			t.Errorf("%s: a rotina não contou a falha", method)
		}
	}
	e.db.Fail("SetVersionStatus")
	e.policy(t, cp.BlueprintRules{BlockFrom: new(cp.SeverityNever)})
	if err := e.Images.Settle(ctx); err == nil {
		t.Error("SetVersionStatus: a rotina não contou a falha")
	}
	e.db.Fail()
}

// Quem não administra vê as exceções da organização e as dos blueprints que usa.
func TestExcecoesQueCadaUmVe(t *testing.T) {
	e, _ := scanned(t)
	ctx := t.Context()
	private := cp.Blueprint{ID: "so-da-bia", Name: "Só da Bia", SessionInit: "claude", Source: cp.BlueprintSnapshot, Private: true, CreatedBy: e.Bia.ID}
	if err := e.Store.CreateBlueprint(ctx, private); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{bp, private.ID} {
		e.except(t, images.ExceptionRequest{Scope: cp.ExceptionBlueprint, TargetID: target, Kind: cp.ExceptionUnverified})
	}
	e.except(t, images.ExceptionRequest{Scope: cp.ExceptionOrganization, Kind: cp.ExceptionVulnerability, VulnID: critical.ID, Package: critical.Package})
	for _, c := range []struct {
		user cp.User
		want int
	}{{e.Admin, 3}, {e.Bia, 3}, {e.Ana, 2}} {
		if list, err := e.Images.Exceptions(ctx, c.user); err != nil || len(list) != c.want {
			t.Errorf("%s vê %d, e não %d (%v)", c.user.Name, len(list), c.want, err)
		}
	}
	for _, method := range []string{"ImageExceptions", "ListBlueprints"} {
		e.db.Fail(method)
		if list, err := e.Images.Exceptions(ctx, e.Ana); err == nil || len(list) == 3 {
			t.Errorf("%s: %v %v", method, list, err)
		}
	}
}

// A situação da assinatura aparece ao lado da verificação.
func TestSituacaoDaAssinatura(t *testing.T) {
	e, _ := scanned(t)
	e.build(t, bp)
	e.tamper(t, bp, 1, func(p *cp.ImageProof) { p.Digest = cptest.DigestOf("outra") })
	if check := e.detail(t, bp).Check; check.SignedAt != nil || !strings.Contains(check.SignatureError, "outra imagem") {
		t.Fatalf("trocada no banco: %+v", check)
	}
	e.restart(true)
	e.vault.down = true
	if check := e.detail(t, bp).Check; check.SignatureError != "" || !strings.Contains(check.SignatureNote, "cofre") {
		t.Fatalf("cofre fora: %+v", check)
	}
	if _, err := e.Images.Security(t.Context(), e.Admin); err == nil {
		t.Fatal("a situação não esconde o cofre fora do ar")
	}
	e.vault.down = false
	e.restart(false)
	if check := e.detail(t, bp).Check; check.SignatureError != "" || !strings.Contains(check.SignatureNote, "não tem cofre") {
		t.Fatalf("sem cofre: %+v", check)
	}
}

// As rotinas rodam sozinhas, e um pedido adianta a das verificações.
func TestRotinas(t *testing.T) {
	e, _ := scanned(t)
	e.policy(t, cp.BlueprintRules{BlockFrom: new(cp.SeverityNever)})
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{}, 2)
	go func() { e.Images.Watch(ctx, time.Hour); done <- struct{}{} }()
	go func() { e.Images.WatchScans(ctx, time.Hour); done <- struct{}{} }()
	e.build(t, bp) // só avisa: quem verifica é a rotina, e o build a acorda
	for e.detail(t, bp).Check.Status != cp.ScanDone {
		if t.Context().Err() != nil {
			t.Fatal("não verificou")
		}
		time.Sleep(time.Millisecond)
	}
	stop()
	<-done
	<-done
}

// A comparação diz quantos blueprints em uso a regra nova impediria, sem contar os que já
// estavam impedidos nem os que o time já fecha.
func TestQuantosBlueprintsARegraImpediria(t *testing.T) {
	e, own := scanned(t)
	*own = []provider.Vulnerability{critical}
	never := cp.BlueprintRules{BlockFrom: new(cp.SeverityNever)}
	e.policy(t, never)
	if v := e.build(t, bp); v.Status != cp.VersionReady {
		t.Fatalf("só avisando: %+v", v)
	}
	count := func(rules cp.BlueprintRules) int {
		t.Helper()
		n, err := e.Images.WouldBlock(t.Context(), cp.TeamPolicy{Blueprints: rules})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(cp.BlueprintRules{BlockFrom: new(cp.SeverityNever), Unverified: new(true)}); n != 1 {
		t.Errorf("ainda sem verificação: %d", n)
	}
	e.routines(t)
	if n := count(cp.BlueprintRules{BlockFrom: new(cp.SeverityNever), Unverified: new(true)}); n != 0 {
		t.Errorf("verificada: %d", n)
	}
	if n := count(cp.BlueprintRules{}); n != 1 {
		t.Errorf("com a falha crítica: %d", n)
	}
	if err := e.create(t, bp); err != nil {
		t.Errorf("contar não muda nada: %v", err)
	}
	e.policy(t, cp.BlueprintRules{})
	e.refused(t, bp, cp.ImageBlocked) // o que a contagem prometeu
	if n := count(cp.BlueprintRules{BlockFrom: new(cp.SeverityMedium)}); n != 0 {
		t.Errorf("já impedido: %d", n)
	}
}
