package profiles

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
)

type entry struct {
	name, text string
	mode       fs.FileMode // zero é um arquivo comum
	kind       byte        // tipo no tar; zero segue mode
}

func zipOf(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		h.SetMode(e.mode | 0o644)
		f, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write([]byte(e.text))
	}
	_ = w.Close()
	return buf.Bytes()
}

func tarOf(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	w := tar.NewWriter(gz)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Mode: 0o644, Size: int64(len(e.text)), Typeflag: tar.TypeReg}
		switch {
		case e.kind != 0:
			h.Typeflag, h.Linkname, h.Size, e.text = e.kind, "/etc/passwd", 0, ""
		case e.mode.IsDir():
			h.Typeflag, h.Size, e.text = tar.TypeDir, 0, ""
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(e.text))
	}
	_ = w.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func TestImportaPacote(t *testing.T) {
	entries := []entry{
		{name: "deploy/", mode: fs.ModeDir}, {name: "deploy/SKILL.md", text: deploySkill}, {name: "deploy/references/a.md", text: "a"},
		{name: "__MACOSX/deploy/._SKILL.md", text: "lixo"}, {name: "deploy/.DS_Store", text: "\x00"},
	}
	for format, data := range map[string][]byte{"zip": zipOf(t, entries...), "tar.gz": tarOf(t, entries...)} {
		files, err := unpack(data, cp.DefaultProfilePolicy)
		if err != nil || len(files) != 2 || files["SKILL.md"] != deploySkill || files["references/a.md"] != "a" {
			t.Errorf("%s: %v %v", format, files, err)
		}
	}
	if files, err := unpack(tarOf(t, entry{name: "./SKILL.md", text: deploySkill}), cp.DefaultProfilePolicy); err != nil || len(files) != 1 {
		t.Errorf("na raiz: %v %v", files, err)
	}
}

// Cada pacote malicioso, nos dois formatos. Nada é gravado em disco.
func TestPacoteMalicioso(t *testing.T) {
	limits := cp.DefaultProfilePolicy
	limits.MaxFiles, limits.MaxFileKB, limits.MaxLevelKB = 5, 16, 64
	skill := entry{name: "SKILL.md", text: deploySkill}
	many, files := []entry{skill}, []entry{skill}
	for i := range 40 {
		many = append(many, entry{name: fmt.Sprintf("p%d/", i), mode: fs.ModeDir})
		files = append(files, entry{name: fmt.Sprintf("f%d.md", i), text: "x"})
	}
	block := strings.Repeat("a", 15<<10)
	cases := map[string]struct {
		entries []entry
		says    string
	}{
		"sobe de pasta":          {[]entry{skill, {name: "../fora.md", text: "x"}}, "sai da pasta"},
		"sobe no meio":           {[]entry{skill, {name: "a/../../fora.md", text: "x"}}, "sai da pasta"},
		"absoluto":               {[]entry{skill, {name: "/etc/cron.md", text: "x"}}, "sai da pasta"},
		"unidade do Windows":     {[]entry{skill, {name: `C:\x.md`, text: "x"}}, "sai da pasta"},
		"mesmo nome duas vezes":  {[]entry{skill, skill}, "duas vezes"},
		"bomba num arquivo":      {[]entry{skill, {name: "a.md", text: strings.Repeat("\x00", 20<<20)}}, "limite"},
		"bomba em vários":        {[]entry{skill, {name: "a.md", text: block}, {name: "b.md", text: block}, {name: "c.md", text: block}, {name: "d.md", text: block}, {name: "e.md", text: block}}, "limite"},
		"arquivos demais":        {files, "arquivos demais"},
		"pastas demais":          {many, "arquivos demais"},
		"bomba no que se ignora": {[]entry{skill, {name: "__MACOSX/a", text: strings.Repeat("a", 20<<20)}}, "limite"},
		"duas skills":            {[]entry{{name: "a/SKILL.md", text: deploySkill}, {name: "b/SKILL.md", text: deploySkill}}, "uma skill só"},
		"sem SKILL.md":           {[]entry{{name: "a/x.md", text: "x"}}, "SKILL.md"},
	}
	for name, c := range cases {
		for format, data := range map[string][]byte{"zip": zipOf(t, c.entries...), "tar.gz": tarOf(t, c.entries...)} {
			if name == "bomba no que se ignora" && format == "zip" {
				continue // no .zip, o que se ignora nem é descompactado
			}
			if _, err := unpack(data, limits); !errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), c.says) {
				t.Errorf("%s, %s: %v", name, format, err)
			}
		}
	}
	for name, mode := range map[string]fs.FileMode{"link": fs.ModeSymlink, "dispositivo": fs.ModeDevice, "fila": fs.ModeNamedPipe} {
		if _, err := unpack(zipOf(t, skill, entry{name: "x.md", text: "/etc/passwd", mode: mode}), limits); err == nil || !strings.Contains(err.Error(), "especial") {
			t.Errorf("zip com %s: %v", name, err)
		}
	}
	for name, kind := range map[string]byte{"link simbólico": tar.TypeSymlink, "link físico": tar.TypeLink, "dispositivo": tar.TypeChar, "fila": tar.TypeFifo} {
		if _, err := unpack(tarOf(t, skill, entry{name: "x.md", kind: kind}), limits); err == nil || !strings.Contains(err.Error(), "especial") {
			t.Errorf("tar com %s: %v", name, err)
		}
	}
}

func TestPacoteCorrompido(t *testing.T) {
	good, bad := zipOf(t, entry{name: "SKILL.md", text: deploySkill}), tarOf(t, entry{name: "SKILL.md", text: strings.Repeat("abc", 3000)})
	unknown := bytes.Clone(good)
	i := bytes.LastIndex(unknown, []byte("PK\x01\x02"))
	unknown[i+10] = 99 // método de compressão que não existe
	broken := bytes.Clone(good)
	broken[len("PK\x03\x04")+26+len("SKILL.md")+4] ^= 0xff
	for name, data := range map[string][]byte{
		"outro formato": []byte("Rar!"), "vazio": nil, "zip cortado": good[:20], "zip com método estranho": unknown, "zip estragado": broken,
		"gzip cortado": bad[:5], "tar cortado": bad[:len(bad)/2],
		"gzip que não é tar": func() []byte {
			var b bytes.Buffer
			w := gzip.NewWriter(&b)
			_, _ = w.Write(bytes.Repeat([]byte("x"), 2048))
			_ = w.Close()
			return b.Bytes()
		}(),
	} {
		if _, err := unpack(data, cp.DefaultProfilePolicy); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
