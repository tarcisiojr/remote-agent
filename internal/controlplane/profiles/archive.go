package profiles

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"path"
	"slices"
	"strings"

	cp "remote-agents/internal/controlplane"
)

// MaxArchiveSize limita o arquivo enviado, ainda compactado.
const MaxArchiveSize = 8 << 20

// tarOverhead é a folga, por entrada, para os cabeçalhos do tar.
const tarOverhead = 4 << 10

// ignoredNames são sobras que os compactadores põem no pacote.
var ignoredNames = []string{"__MACOSX", ".DS_Store", "Thumbs.db"}

// unpacker junta os arquivos de um pacote em memória, dentro dos limites. Nada
// é gravado em disco, e o tamanho que o pacote declara não conta: só o que sai
// dele descompactado.
type unpacker struct {
	policy  cp.ProfilePolicy
	files   map[string]string
	entries int
	size    int
}

// unpack abre um .zip ou .tar.gz com uma skill.
func unpack(data []byte, policy cp.ProfilePolicy) (map[string]string, error) {
	u := &unpacker{policy: policy, files: map[string]string{}}
	var err error
	switch {
	case bytes.HasPrefix(data, []byte("PK\x03\x04")):
		err = u.zip(data)
	case bytes.HasPrefix(data, []byte("\x1f\x8b")):
		err = u.tarGz(data)
	default:
		return nil, invalid("envie um arquivo .zip ou .tar.gz")
	}
	if err != nil {
		return nil, err
	}
	return stripRoot(u.files)
}

func (u *unpacker) zip(data []byte) error {
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return invalid("não consegui ler o .zip")
	}
	for _, f := range r.File {
		if err := u.count(); err != nil {
			return err
		}
		mode := f.Mode()
		if mode.IsDir() {
			continue
		}
		if !mode.IsRegular() {
			return invalid("%q é um link ou arquivo especial, e só arquivos comuns são aceitos", f.Name)
		}
		name, skip, err := entryName(f.Name)
		if err != nil {
			return err
		}
		if skip {
			continue
		}
		content, err := f.Open()
		if err != nil {
			return invalid("não consegui abrir %q dentro do .zip", name)
		}
		err = u.add(name, content)
		_ = content.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func (u *unpacker) tarGz(data []byte) error {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return invalid("não consegui ler o .tar.gz")
	}
	// Pular uma entrada também a descompacta: o teto vale para o fluxo inteiro.
	limit := int64(u.policy.MaxLevelKB)<<10 + int64(u.maxEntries())*tarOverhead
	stream := &io.LimitedReader{R: gz, N: limit}
	r := tar.NewReader(stream)
	for {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if stream.N <= 0 {
			return u.tooLarge()
		}
		if err != nil {
			return invalid("não consegui ler o .tar.gz")
		}
		if err := u.count(); err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeDir, tar.TypeXGlobalHeader:
			continue
		case tar.TypeReg:
		default:
			return invalid("%q é um link ou arquivo especial, e só arquivos comuns são aceitos", h.Name)
		}
		name, skip, err := entryName(h.Name)
		if err != nil {
			return err
		}
		if skip {
			continue
		}
		if err := u.add(name, r); err != nil {
			return err
		}
	}
}

// maxEntries conta também as pastas, que não são arquivos da skill.
func (u *unpacker) maxEntries() int { return 4 * (u.policy.MaxFiles + 1) }

func (u *unpacker) count() error {
	if u.entries++; u.entries > u.maxEntries() {
		return invalid("o pacote tem arquivos demais; o limite é de %d por skill", u.policy.MaxFiles)
	}
	return nil
}

func (u *unpacker) tooLarge() error {
	return invalid("descompactado, o pacote passa do limite de %d KB", u.policy.MaxLevelKB)
}

func (u *unpacker) add(name string, content io.Reader) error {
	if _, ok := u.files[name]; ok {
		return invalid("%q aparece duas vezes no pacote", name)
	}
	if len(u.files) > u.policy.MaxFiles {
		return invalid("o pacote tem arquivos demais; o limite é de %d por skill", u.policy.MaxFiles)
	}
	limit := u.policy.MaxFileKB << 10
	data, err := io.ReadAll(io.LimitReader(content, int64(limit)+1))
	if err != nil {
		return invalid("%q está corrompido", name)
	}
	if len(data) > limit {
		return invalid("%s passa do limite de %d KB por arquivo", name, u.policy.MaxFileKB)
	}
	if u.size += len(data); u.size > u.policy.MaxLevelKB<<10 {
		return u.tooLarge()
	}
	u.files[name] = string(data)
	return nil
}

// entryName confere o nome de uma entrada do pacote. Um caminho que sai da
// pasta recusa o pacote inteiro, em vez de ser corrigido em silêncio.
func entryName(raw string) (name string, skip bool, err error) {
	name = strings.TrimPrefix(raw, "./")
	if name == "" || strings.HasPrefix(raw, "/") || strings.ContainsAny(name, `\:`) || path.Clean(name) != name || name == ".." || strings.HasPrefix(name, "../") {
		return "", false, invalid("o caminho %q sai da pasta da skill ou não é aceito", raw)
	}
	for _, part := range strings.Split(name, "/") {
		if slices.Contains(ignoredNames, part) {
			return "", true, nil
		}
	}
	return name, false, nil
}

// stripRoot tira a pasta que envolve a skill, se o pacote tiver uma.
func stripRoot(files map[string]string) (map[string]string, error) {
	if _, ok := files[skillFile]; ok {
		return files, nil
	}
	root := ""
	for name := range files {
		first, _, nested := strings.Cut(name, "/")
		if !nested || root != "" && first != root {
			return nil, invalid("o pacote precisa ter uma skill só, com o %s na raiz ou numa pasta", skillFile)
		}
		root = first
	}
	out := make(map[string]string, len(files))
	for name, text := range files {
		out[strings.TrimPrefix(name, root+"/")] = text
	}
	if _, ok := out[skillFile]; !ok {
		return nil, invalid("não achei o %s no pacote", skillFile)
	}
	return out, nil
}
