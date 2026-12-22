package provider

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode"
)

// ScanReport é o que uma verificação achou.
type ScanReport struct {
	// DBAt é de quando é a base de falhas usada.
	DBAt            time.Time
	Vulnerabilities []Vulnerability
}

// Vulnerability é uma falha conhecida num pacote da imagem.
type Vulnerability struct {
	ID      string `json:"id"`
	Package string `json:"package"`
	Version string `json:"version"`
	// Fixed são as versões que a corrigem; vazio se não há correção.
	Fixed    string `json:"fixed,omitempty"`
	Severity string `json:"severity"` // ver Severities
	Title    string `json:"title,omitempty"`
	URL      string `json:"url,omitempty"`
}

// Key identifica a falha: a mesma, no mesmo pacote e na mesma versão dele.
func (v Vulnerability) Key() [3]string { return [3]string{v.ID, v.Package, v.Version} }

// Severities são as gravidades, da maior para a menor, como o verificador as escreve.
var Severities = []string{"CRITICAL", "HIGH", "MEDIUM", "LOW", "UNKNOWN"}

// Limites da saída. Ela vem de um contêiner que leu conteúdo hostil, e nada nela é
// aproveitado se algo sai do formato: um pedaço ignorado seria uma falha escondida.
const (
	scanOutputLimit  = 10 << 20
	scanMaxFindings  = 50_000
	scanFieldLimit   = 300
	scanVersionLimit = 1000 // a lista de versões corrigidas pode ser longa
)

var (
	vulnerabilityID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{2,99}$`)
	errScanOutput   = errors.New("a saída do verificador não tem o formato esperado")
)

type scanLine struct {
	Class *string `json:"class"`
	Type  string  `json:"type"`
	End   bool    `json:"end"`
	Vulnerability
}

func parseDBDate(line []byte) (time.Time, error) {
	var v struct {
		VulnerabilityDB struct{ UpdatedAt time.Time }
	}
	if err := json.Unmarshal(line, &v); err != nil || v.VulnerabilityDB.UpdatedAt.IsZero() {
		return time.Time{}, fmt.Errorf("%w: sem a data da base", errScanOutput)
	}
	return v.VulnerabilityDB.UpdatedAt.UTC(), nil
}

// parseScan lê a saída de trivyScript: a data da base, uma linha por conjunto de
// pacotes, uma por falha e a do fim.
func parseScan(out []byte) (ScanReport, error) {
	scanner := bufio.NewScanner(bytes.NewReader(out))
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	var (
		report ScanReport
		seen   = map[[3]string]bool{}
		sets   int
		done   bool
	)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		switch {
		case len(line) == 0:
			continue
		case done:
			return ScanReport{}, fmt.Errorf("%w: há texto depois do fim", errScanOutput)
		case report.DBAt.IsZero():
			var err error
			if report.DBAt, err = parseDBDate(line); err != nil {
				return ScanReport{}, err
			}
			continue
		}
		var l scanLine
		dec := json.NewDecoder(bytes.NewReader(line))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&l); err != nil {
			return ScanReport{}, fmt.Errorf("%w: %w", errScanOutput, err)
		}
		if _, err := dec.Token(); !errors.Is(err, io.EOF) {
			return ScanReport{}, fmt.Errorf("%w: sobra texto numa linha", errScanOutput)
		}
		switch {
		case l.End:
			done = true
		case l.Class != nil:
			sets++
		default:
			if err := l.check(); err != nil {
				return ScanReport{}, err
			}
			if v := l.Vulnerability; !seen[v.Key()] {
				seen[v.Key()] = true
				report.Vulnerabilities = append(report.Vulnerabilities, v)
			}
			if len(seen) > scanMaxFindings {
				return ScanReport{}, errTooLong
			}
		}
	}
	switch {
	case scanner.Err() != nil:
		return ScanReport{}, fmt.Errorf("%w: %w", errScanOutput, scanner.Err())
	case !done:
		return ScanReport{}, fmt.Errorf("%w: ela veio cortada", errScanOutput)
	case sets == 0:
		return ScanReport{}, fmt.Errorf("%w: nenhum sistema nem pacote reconhecido na imagem", errScanOutput)
	}
	return report, nil
}

// check valida a falha e limpa os textos que a tela mostra.
func (v *Vulnerability) check() error {
	known := false
	for _, s := range Severities {
		known = known || s == v.Severity
	}
	if !known || !vulnerabilityID.MatchString(v.ID) || v.Package == "" || v.Version == "" ||
		len(v.Package) > scanFieldLimit || len(v.Version) > scanFieldLimit || len(v.Fixed) > scanVersionLimit {
		return fmt.Errorf("%w: falha inválida", errScanOutput)
	}
	v.Package, v.Version, v.Fixed = plainText(v.Package, scanFieldLimit), plainText(v.Version, scanFieldLimit), plainText(v.Fixed, scanVersionLimit)
	v.Title = plainText(v.Title, scanFieldLimit)
	if !strings.HasPrefix(v.URL, "https://") || len(v.URL) > scanFieldLimit || strings.ContainsFunc(v.URL, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		v.URL = ""
	}
	return nil
}

// plainText tira os caracteres que não se veem, e corta o que passa de limit bytes.
func plainText(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return ' '
		case !unicode.IsPrint(r):
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	if len(s) > limit {
		s = strings.ToValidUTF8(s[:limit], "")
	}
	return s
}
