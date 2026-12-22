package images

import (
	"context"
	"crypto/ecdsa"
	"errors"
	"fmt"
	"sync"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/imagesign"
)

// KeyStore guarda a chave de assinatura no cofre.
type KeyStore interface {
	SigningKey(ctx context.Context) (cp.SigningKey, error)
	// CreateSigningKey não troca a que já existe: devolve false.
	CreateSigningKey(ctx context.Context, key cp.SigningKey) (bool, error)
	SetSigningKey(ctx context.Context, key cp.SigningKey) error
}

// previousTTL é por quanto tempo a chave anterior ainda confere depois de trocada:
// sobra para assinar tudo de novo, mesmo com o banco fora do ar por algumas horas.
const previousTTL = 24 * time.Hour

// keys é a chave em uso. Fica em memória depois da primeira leitura: o cofre fora do
// ar por pouco tempo não impede de criar sandboxes.
type keys struct {
	store KeyStore
	now   func() time.Time

	mu     sync.Mutex
	loaded bool
	keyring
}

type keyring struct {
	current, previous *ecdsa.PrivateKey
	previousUntil     time.Time
	adopted           bool
}

// verifiers são as chaves públicas que valem agora.
func (r keyring) verifiers(now time.Time) []*ecdsa.PublicKey {
	out := []*ecdsa.PublicKey{&r.current.PublicKey}
	if r.previous != nil && now.Before(r.previousUntil) {
		out = append(out, &r.previous.PublicKey)
	}
	return out
}

func (r keyring) fingerprint() string { return imagesign.Fingerprint(&r.current.PublicKey) }

func (r keyring) encode() (cp.SigningKey, error) {
	out := cp.SigningKey{PreviousUntil: r.previousUntil, Adopted: r.adopted}
	var err error
	if out.Current, err = imagesign.Encode(r.current); err != nil {
		return out, err
	}
	if r.previous != nil {
		out.Previous, err = imagesign.Encode(r.previous)
	}
	return out, err
}

func decode(saved cp.SigningKey) (keyring, error) {
	r := keyring{previousUntil: saved.PreviousUntil, adopted: saved.Adopted}
	var err error
	if r.current, err = imagesign.Decode(saved.Current); err != nil {
		return keyring{}, err
	}
	if saved.Previous != "" {
		r.previous, err = imagesign.Decode(saved.Previous)
	}
	return r, err
}

var errVault = errors.New("não foi possível conferir a assinatura da imagem; tente de novo em instantes")

func vaultDown(err error) error {
	return fmt.Errorf("%w: %w: %w", cp.ErrSecretsUnavailable, errVault, err)
}

// get devolve a chave, e a cria na primeira partida.
func (k *keys) get(ctx context.Context) (keyring, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.loaded {
		return k.keyring, nil
	}
	saved, err := k.store.SigningKey(ctx)
	if err == nil && saved.Current == "" {
		saved, err = k.create(ctx)
	}
	if err != nil {
		return keyring{}, vaultDown(err)
	}
	if k.keyring, err = decode(saved); err != nil {
		return keyring{}, vaultDown(err)
	}
	k.loaded = true
	return k.keyring, nil
}

func (k *keys) create(ctx context.Context) (cp.SigningKey, error) {
	key, err := imagesign.Generate()
	if err != nil {
		return cp.SigningKey{}, err
	}
	fresh, err := keyring{current: key}.encode()
	if err != nil {
		return cp.SigningKey{}, err
	}
	created, err := k.store.CreateSigningKey(ctx, fresh)
	if err != nil || created {
		return fresh, err
	}
	return k.store.SigningKey(ctx) // outra partida chegou antes: vale a dela
}

// change grava a chave que fn devolver; a de memória só muda depois do cofre.
func (k *keys) change(ctx context.Context, fn func(keyring) (keyring, error)) (keyring, error) {
	if _, err := k.get(ctx); err != nil {
		return keyring{}, err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	next, err := fn(k.keyring)
	if err != nil {
		return keyring{}, err
	}
	saved, err := next.encode()
	if err != nil {
		return keyring{}, err
	}
	if err := k.store.SetSigningKey(ctx, saved); err != nil {
		return keyring{}, vaultDown(err)
	}
	k.keyring = next
	return next, nil
}

// rotate troca a chave. leaked descarta a de agora na hora.
func (k *keys) rotate(ctx context.Context, leaked bool) (keyring, error) {
	return k.change(ctx, func(r keyring) (keyring, error) {
		key, err := imagesign.Generate()
		if err != nil {
			return r, err
		}
		next := keyring{current: key, adopted: r.adopted}
		if leaked {
			// Uma imagem ainda sem assinatura não pode ser adotada com a chave nova: quem
			// tinha a antiga pode ter mexido no banco.
			next.adopted = true
		} else {
			next.previous, next.previousUntil = r.current, k.now().Add(previousTTL)
		}
		return next, nil
	})
}

// endAdoption guarda que nenhuma outra imagem sem assinatura será aceita.
func (k *keys) endAdoption(ctx context.Context) error {
	_, err := k.change(ctx, func(r keyring) (keyring, error) {
		r.adopted = true
		return r, nil
	})
	return err
}

// forgetPrevious tira do cofre a chave anterior, que já não confere nada.
func (k *keys) forgetPrevious(ctx context.Context) error {
	_, err := k.change(ctx, func(r keyring) (keyring, error) {
		r.previous, r.previousUntil = nil, time.Time{}
		return r, nil
	})
	return err
}
