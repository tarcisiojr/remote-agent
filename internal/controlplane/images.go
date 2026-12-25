package controlplane

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"strings"
	"time"

	"remote-agents/internal/controlplane/imagesign"
)

// Este arquivo diz o que o domínio sabe das imagens. Quem as assina e confere é o
// pacote images, por ImageGuard.

// ImageProof liga uma imagem ao conteúdo dela. Uma imagem pronta, que não foi
// construída aqui, tem assinatura e não tem digest.
type ImageProof struct {
	Digest    string            `json:"digest,omitempty"`
	Signature *imagesign.Signed `json:"signature,omitempty"`
	// Adoptable marca a imagem guardada sem assinatura, de antes de elas existirem ou
	// de uma instalação sem cofre. Só vale até a adoção terminar.
	Adoptable bool `json:"adoptable,omitempty"`
}

// ImageUse é uma imagem no lugar em que é usada: o que a assinatura precisa cobrir.
type ImageUse struct {
	Kind    string // imagesign.KindBlueprint ou KindAgent
	ID      string
	Version int // 0 num blueprint nunca editado e num agente
	Image   string
	Source  string // ver ImageSource
	Proof   ImageProof
	// TeamID é o time do blueprint.
	TeamID string
	// Platform marca a imagem que vem da configuração da instalação, e não do banco.
	Platform bool
}

// what é como se fala da imagem num erro.
func (u ImageUse) what() string {
	if u.Platform && u.ID == BrowserImageID {
		return "do navegador das sandboxes"
	}
	if u.Platform && u.ID == WebEditorImageID {
		return "do editor no navegador"
	}
	if u.Kind == imagesign.KindAgent {
		return "do agente " + u.ID
	}
	return "deste blueprint"
}

// ImageUse é a imagem em vigor do blueprint.
func (b Blueprint) ImageUse() ImageUse {
	return ImageUse{Kind: imagesign.KindBlueprint, ID: b.ID, Version: b.Version, Image: b.Image, Source: b.ImageSource, Proof: b.Proof, TeamID: b.TeamID,
		Platform: b.Source == BlueprintBuiltin && b.Version == 0}
}

// ImageUse é a imagem desta versão do blueprint, que é do time teamID.
func (v BlueprintVersion) ImageUse(teamID string) ImageUse {
	return ImageUse{Kind: imagesign.KindBlueprint, ID: v.BlueprintID, Version: v.Version, Image: v.Image, Source: ImageSource(v.Devcontainer, v.Dockerfile), Proof: v.Proof, TeamID: teamID}
}

// ImageUse é a imagem da instalação do agente. Ela não leva os passos: os de agora
// podem ser de uma instalação que ainda não terminou ou que falhou, e até lá vale a
// imagem anterior.
func (a Agent) ImageUse() ImageUse {
	return ImageUse{Kind: imagesign.KindAgent, ID: a.ID, Image: a.Image, Proof: a.Proof, Platform: !a.Custom}
}

// BrowserImageID identifica a imagem do navegador entre as da plataforma.
const BrowserImageID = "browser"

// PlatformImages são as imagens que vêm com a instalação e são montadas nas sandboxes: a
// de cada agente, a do navegador e a do editor.
func (c Config) PlatformImages() map[string]string {
	images := map[string]string{}
	maps.Copy(images, c.AgentImages)
	for id, image := range map[string]string{BrowserImageID: c.BrowserImage, WebEditorImageID: c.WebEditorImage} {
		if image != "" {
			images[id] = image
		}
	}
	return images
}

// BrowserImageUse é a imagem do navegador. Ela vem da instalação: é verificada, e as
// falhas aparecem para quem administra, mas não é assinada nem impedida pelas regras.
func BrowserImageUse(image string) ImageUse {
	return ImageUse{Kind: imagesign.KindAgent, ID: BrowserImageID, Image: image, Platform: true}
}

// resolveBrowser diz qual imagem do navegador montar, ou que a instalação não o oferece.
func (s *Service) resolveBrowser(ctx context.Context, rules Rules) (string, error) {
	if s.cfg.BrowserImage == "" {
		return "", fmt.Errorf("%w: esta instalação não oferece o navegador que o blueprint liga; tire-o do blueprint ou peça a quem a opera que o configure (CP_BROWSER_IMAGE)", ErrInvalidInput)
	}
	return s.images.Resolve(ctx, BrowserImageUse(s.cfg.BrowserImage), rules)
}

// ImageSource resume os arquivos de que a imagem saiu.
func ImageSource(files ...string) string {
	h := sha256.New()
	for _, f := range files {
		fmt.Fprintf(h, "%d:%s", len(f), f)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ImageRepo tira do nome o servidor, que muda quando a instalação troca de registry.
func ImageRepo(image string) string {
	host, rest, ok := strings.Cut(image, "/")
	if ok && (strings.ContainsAny(host, ".:") || host == "localhost") {
		return rest
	}
	return image
}

// Prefixos das imagens que a instalação constrói.
const (
	blueprintImagePrefix = "remote-agents/blueprint-"
	agentImagePrefix     = "remote-agents/agent-"
)

// BuiltImage diz se o nome é de uma imagem que a instalação constrói.
func BuiltImage(image string) bool {
	repo := ImageRepo(image)
	return strings.HasPrefix(repo, blueprintImagePrefix) || strings.HasPrefix(repo, agentImagePrefix)
}

// IsBlueprintImage diz se a imagem é de uma versão de blueprint construída aqui.
func IsBlueprintImage(image string) bool {
	return strings.HasPrefix(ImageRepo(image), blueprintImagePrefix)
}

// AgentOfImage é o agente de quem a imagem é uma instalação.
func AgentOfImage(image string) (string, bool) {
	repo, _, _ := strings.Cut(ImageRepo(image), ":")
	return strings.CutPrefix(repo, agentImagePrefix)
}

// IsAgentImage diz se a imagem é de uma instalação do agente id.
func IsAgentImage(image, id string) bool {
	agent, ok := AgentOfImage(image)
	return ok && agent == id
}

// BlueprintImageName é o nome da imagem de uma versão. O sufixo evita reusar a de um
// blueprint restaurado.
func BlueprintImageName(id string, version int, suffix string) string {
	return fmt.Sprintf("%s%s:%d-%s", blueprintImagePrefix, id, version, suffix)
}

// Códigos de ImageError, que a API repassa.
const (
	ImageSignature  = "image_signature"
	ImageMissing    = "image_missing"
	ImageBlocked    = "image_blocked"
	ImageUnverified = "image_unverified"
)

// ImageError recusa uma imagem e diz o que fazer.
type ImageError struct{ Code, Message string }

func (e *ImageError) Error() string { return e.Message }

func (e *ImageError) Unwrap() error { return ErrInvalidInput }

// ByRules diz que a recusa vem das regras sobre falhas, e não de a imagem ser outra.
func (e *ImageError) ByRules() bool { return e.Code == ImageBlocked || e.Code == ImageUnverified }

const rebuildHint = "Construa de novo a versão, ou peça a quem edita o blueprint"

// NewImageError monta a recusa da imagem.
func NewImageError(code string, use ImageUse, detail string) *ImageError {
	hint := rebuildHint
	if use.Kind == imagesign.KindAgent {
		hint = "Peça a quem administra a plataforma que instale o agente de novo"
	}
	switch code {
	case ImageMissing:
		return &ImageError{code, fmt.Sprintf("A imagem %s não está nesta instalação. %s.", use.what(), hint)}
	case ImageSignature:
		return &ImageError{code, fmt.Sprintf("A assinatura da imagem %s não confere: %s. %s.", use.what(), detail, hint)}
	}
	const except = "peça uma exceção a quem administra a plataforma"
	if code == ImageUnverified && detail == ScanReasons[ScanNothing] { // esperar não muda nada
		return &ImageError{code, fmt.Sprintf("A imagem %s foi impedida porque não dá para verificá-la: %s. Para usá-la, %s.", use.what(), detail, except)}
	}
	if code == ImageUnverified {
		return &ImageError{code, fmt.Sprintf("A imagem %s foi impedida porque não está verificada: %s. Espere a verificação ou %s.", use.what(), detail, except)}
	}
	if use.Kind == imagesign.KindAgent {
		return &ImageError{code, fmt.Sprintf("A imagem %s foi impedida: %s. Quem administra a plataforma pode instalá-lo de novo, com a correção, ou registrar uma exceção.", use.what(), detail)}
	}
	return &ImageError{code, fmt.Sprintf("A imagem %s foi impedida: %s. Construa-a de novo com a correção ou %s.", use.what(), detail, except)}
}

// ImageGuard confere e assina as imagens.
type ImageGuard interface {
	// Resolve confere a imagem de um ambiente novo, com as regras do time dele, e
	// devolve como o provider a usa. ImageError diz por que ela não serve.
	Resolve(ctx context.Context, use ImageUse, rules Rules) (string, error)
	// Seal assina uma imagem que acabou de ser construída, ou a escolha de uma pronta.
	Seal(ctx context.Context, use ImageUse) (ImageProof, error)
	// Reseal confere a imagem de from e a assina para to, que a reaproveita.
	Reseal(ctx context.Context, from, to ImageUse) (ImageProof, error)
	// Inspect verifica a imagem que acabou de ser construída, se as regras impedem
	// alguma. ImageError diz que ela não pode valer.
	Inspect(ctx context.Context, use ImageUse, rules Rules) error
	// KeepBase guarda a cópia da imagem base que um build deixou no registry, para
	// verificá-la. digest vazio é um build que não a deixou.
	KeepBase(ctx context.Context, image, digest string) error
	// Discard apaga as imagens que ninguém usa mais e diz, na mesma ordem, o que houve
	// com cada uma: provider.ErrInUse se algo ainda depende do nome ou do conteúdo dela.
	// A que já não existia conta como apagada.
	Discard(ctx context.Context, images []string) []error
	// Confirm diz se a imagem que use passou a segurar, e que já está no banco, continua na
	// instalação: Discard pode tê-la apagado logo antes. ImageError com ImageMissing se ela
	// saiu ou está saindo; outro erro, se não deu para saber.
	Confirm(ctx context.Context, use ImageUse) error
	// Views diz o que se sabe de cada imagem, na mesma ordem, com as regras do time dela.
	Views(ctx context.Context, uses []ImageUse) ([]ImageView, error)
	// Findings são as falhas da imagem.
	Findings(ctx context.Context, use ImageUse) ([]FindingView, error)
	// Request pede para verificá-la de novo.
	Request(ctx context.Context, use ImageUse) error
}

// plainImages usa as imagens pelo nome, sem conferir nada: é o de quem monta o
// domínio sem o pacote images.
type plainImages struct{}

func (plainImages) Resolve(_ context.Context, use ImageUse, _ Rules) (string, error) {
	return use.Image, nil
}

func (plainImages) Seal(_ context.Context, use ImageUse) (ImageProof, error) { return use.Proof, nil }

func (plainImages) Reseal(_ context.Context, from, _ ImageUse) (ImageProof, error) {
	return from.Proof, nil
}

func (plainImages) Inspect(context.Context, ImageUse, Rules) error { return nil }

func (plainImages) KeepBase(context.Context, string, string) error { return nil }

func (plainImages) Discard(_ context.Context, images []string) []error {
	return make([]error, len(images))
}

func (plainImages) Confirm(context.Context, ImageUse) error { return nil }

func (plainImages) Views(_ context.Context, uses []ImageUse) ([]ImageView, error) {
	return make([]ImageView, len(uses)), nil
}

func (plainImages) Findings(context.Context, ImageUse) ([]FindingView, error) { return nil, nil }

func (plainImages) Request(context.Context, ImageUse) error { return ErrInvalidInput }

// UseImages liga a conferência das imagens. Chame antes de começar a atender.
func (s *Service) UseImages(g ImageGuard) { s.images = g }

// Images é quem confere e assina as imagens.
func (s *Service) Images() ImageGuard { return s.images }

// checkImages recusa, sem mexer em nada, o ambiente novo que não daria para criar: pela
// imagem do blueprint, pela de um agente homologado ou por agent, o que ele vai rodar,
// ser um que as regras impedem.
func (s *Service) checkImages(ctx context.Context, bp Blueprint, agent string, rules Rules) error {
	if bp.Image != "" {
		if _, err := s.images.Resolve(ctx, bp.ImageUse(), rules); err != nil {
			return err
		}
	}
	if bp.Browser {
		if _, err := s.resolveBrowser(ctx, rules); err != nil {
			return err
		}
	}
	agents, err := s.Agents(ctx)
	if err != nil {
		return err
	}
	_, blocked, err := s.agentImages(ctx, agents, rules)
	if err != nil {
		return err
	}
	return blocked[agent]
}

// SigningKey é a chave que assina as imagens, em PEM. A anterior ainda confere até
// PreviousUntil, enquanto tudo é assinado de novo.
type SigningKey struct {
	Current       string
	Previous      string
	PreviousUntil time.Time
	// Adopted diz que as imagens de antes das assinaturas já foram assinadas: a
	// partir daí, uma sem assinatura nunca mais é aceita.
	Adopted bool
}
