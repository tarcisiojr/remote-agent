package blueprints

import (
	"context"
	"errors"
	"fmt"
	"slices"

	cp "remote-agents/internal/controlplane"
)

// fixToApply diz qual imagem refazer porque surgiu a correção de uma falha dela; vazio,
// nenhuma. Só contam as falhas que a regra impede ou, se ela só avisa, as críticas, e
// nunca as que já vêm da imagem base: quem a troca é quem atualiza a plataforma.
//
// Cada imagem motiva uma atualização, e cada blueprint, uma por semana. Se a falha está num
// pacote fixado no Dockerfile, insistir não resolve: a pessoa é avisada.
func (s *Service) fixToApply(ctx context.Context, u cp.Upkeep) (string, error) {
	b, err := s.ByID(ctx, u.BlueprintID)
	if errors.Is(err, cp.ErrInvalidInput) { // saiu do catálogo
		return "", nil
	}
	if err != nil {
		return "", err
	}
	digest := b.Proof.Digest
	if v, _, err := s.refreshable(ctx, b); digest == "" || errors.Is(err, ErrNoRefresh) || err == nil && v.Dockerfile == "" {
		return "", nil
	} else if err != nil {
		return "", err
	}
	runs, err := s.store.ListRuns(ctx, b.ID)
	if err != nil {
		return "", err
	}
	runs = slices.DeleteFunc(runs, func(r cp.BlueprintRun) bool { return r.Reason != cp.RunByFix || blockedFix(r) })
	if slices.ContainsFunc(runs, func(r cp.BlueprintRun) bool { return r.FixDigest == digest }) {
		return "", nil
	}
	flaws, err := s.fixable(ctx, b)
	if err != nil || len(flaws) == 0 {
		return "", err
	}
	if len(runs) == 0 {
		return digest, nil
	}
	if last := runs[0]; last.State == cp.RunDone && last.Version == b.Version {
		// A que já estava na primeira verificação passou pela atualização.
		if i := slices.IndexFunc(flaws, func(f cp.FindingView) bool { return f.Since == nil }); i >= 0 {
			return "", s.tellStuck(ctx, u, b, digest, flaws[i])
		}
	}
	if s.now().Sub(runs[0].CreatedAt) < fixEvery {
		return "", nil
	}
	return digest, nil
}

// fixable são as falhas da imagem em vigor que têm correção e pedem uma atualização.
func (s *Service) fixable(ctx context.Context, b cp.Blueprint) ([]cp.FindingView, error) {
	policy, err := s.sandboxes.PolicyFor(ctx, b.TeamID)
	if err != nil {
		return nil, err
	}
	from := policy.Blueprints.BlockFrom.Value
	if from == cp.SeverityNever {
		from = cp.SeverityCritical
	}
	list, err := s.sandboxes.Images().Findings(ctx, b.ImageUse())
	return slices.DeleteFunc(list, func(f cp.FindingView) bool {
		return f.Group != cp.FindingOwn || f.Fixed == "" || !from.Covers(f.Severity)
	}), err
}

// tellStuck conta, uma vez por imagem, que refazê-la não trouxe a correção.
func (s *Service) tellStuck(ctx context.Context, u cp.Upkeep, b cp.Blueprint, digest string, f cp.FindingView) error {
	why := fmt.Sprintf("a falha %s em %s continua depois de refazer a imagem", f.ID, f.Package)
	if err := s.skip(ctx, u, b, cp.RunByFix, digest, why); err != nil {
		return err
	}
	owner := s.ownerOf(ctx, cp.BlueprintRun{ResponsibleID: u.ResponsibleID}, b)
	s.tell(owner, u.ResponsibleID, b.Name, why+". O Dockerfile precisa mudar: procure uma versão fixada.")
	return nil
}
