package provider

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var _ ImageScanner = (*Docker)(nil)

// CanScan diz se há um verificador configurado.
func (d *Docker) CanScan() bool { return d.Scan.Image != "" }

// imageMountAPI é a primeira versão da API que monta uma imagem (Docker 28).
const imageMountAPI = 48

// Nomes dos contêineres de verificar e de baixar a base, que podem rodar juntos. Cada um
// é fixo: roda um por vez, e o de um control plane que caiu no meio dá lugar ao próximo.
const (
	scanContainer   = "ra-scan"
	scanDBContainer = "ra-scan-db"
)

func (d *Docker) scanName(name string) string {
	if d.Instance == "" {
		return name
	}
	return name + "." + d.Instance
}

// ScanImage monta a imagem só para leitura num contêiner sem rede. Ele é root para
// ler as pastas fechadas da imagem, que de outro jeito seriam puladas sem aviso, e a
// única permissão que tem é essa. Não é DAC_READ_SEARCH, que lê menos: com ela, o
// perfil do Docker libera open_by_handle_at, por onde se alcança o disco do host.
func (d *Docker) ScanImage(ctx context.Context, ref string) (ScanReport, error) {
	if err := d.canMountImages(ctx); err != nil {
		return ScanReport{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, scanTimeout)
	defer cancel()
	host := d.scanHost(true)
	host["NetworkMode"] = "none"
	host["CapAdd"] = []string{"DAC_OVERRIDE"}
	host["Mounts"] = append(host["Mounts"].([]map[string]any), map[string]any{"Type": "image", "Source": ref, "Target": "/target", "ReadOnly": true})
	out, err := d.runScanner(ctx, scanContainer, []string{trivyScript, "scan", "rootfs", "/target"}, nil, host)
	if err != nil {
		return ScanReport{}, err
	}
	return parseScan(out)
}

// UpdateScanDB baixa a base num contêiner à parte, o único que tem saída e escreve no
// volume, e que não vê imagem nenhuma.
func (d *Docker) UpdateScanDB(ctx context.Context) (time.Time, error) {
	ctx, cancel := context.WithTimeout(ctx, updateTimeout)
	defer cancel()
	host := d.scanHost(false)
	host["NetworkMode"] = "none"
	if d.Scan.DBRepository != "" && d.Scan.Network != "" {
		host["NetworkMode"] = d.Scan.Network
	}
	out, err := d.runScanner(ctx, scanDBContainer, []string{updateScript}, d.Scan.updateEnv(false), host)
	if err != nil {
		return time.Time{}, err
	}
	return scanDBDate(out)
}

func (d *Docker) canMountImages(ctx context.Context) error {
	var v struct{ ApiVersion string }
	if err := d.do(ctx, http.MethodGet, "/version", nil, &v); err != nil {
		return err
	}
	major, minor, _ := strings.Cut(v.ApiVersion, ".")
	if n, err := strconv.Atoi(minor); major != "1" || err != nil || n < imageMountAPI {
		return ErrScanUnsupported
	}
	return nil
}

// scanHost é o isolamento comum: nada além da base e do temporário, que é memória.
func (d *Docker) scanHost(readOnly bool) map[string]any {
	return map[string]any{
		"ReadonlyRootfs": true,
		"CapDrop":        []string{"ALL"},
		"SecurityOpt":    []string{"no-new-privileges:true"},
		"IpcMode":        "none",
		"Tmpfs":          map[string]string{"/tmp": "size=512m,mode=1777"},
		"Memory":         int64(scanMemoryMB) << 20,
		"MemorySwap":     int64(scanMemoryMB) << 20,
		"CpuPeriod":      cpuPeriod,
		"CpuQuota":       cpuPeriod,
		"PidsLimit":      scanPidsLimit,
		"RestartPolicy":  map[string]string{"Name": "no"},
		// Cortada, a saída não vale: falta a primeira linha.
		"LogConfig": map[string]any{"Type": "json-file", "Config": map[string]string{"max-size": "30m", "max-file": "1"}},
		"Mounts":    []map[string]any{{"Type": "volume", "Source": d.Scan.Volume, "Target": "/db", "ReadOnly": readOnly}},
	}
}

// runScanner roda o script no verificador e devolve a saída dele.
func (d *Docker) runScanner(ctx context.Context, name string, cmd []string, env map[string]string, host map[string]any) ([]byte, error) {
	name = d.scanName(name)
	if err := d.pullOnce(ctx, d.Scan.Image); err != nil {
		return nil, err
	}
	if err := d.createVolume(ctx, d.Scan.Volume, map[string]string{labelPrefix + "scan-db": "true"}); err != nil {
		return nil, err
	}
	if err := d.Delete(ctx, name); err != nil && !errors.Is(err, ErrNotFound) {
		return nil, fmt.Errorf("apagando a verificação anterior: %w", err)
	}
	id, err := d.createContainer(ctx, "?name="+url.QueryEscape(name), map[string]any{
		"Image": d.Scan.Image, "User": "0:0", "WorkingDir": "/tmp", "Entrypoint": []string{"sh", "-c"}, "Cmd": cmd, "Env": envList(env),
		"Labels": d.labels(map[string]string{labelPrefix + "scan": "true"}), "HostConfig": host,
	})
	if err != nil {
		return nil, err
	}
	defer func() { _ = d.Delete(context.WithoutCancel(ctx), id) }()
	if err := d.start(ctx, id); err != nil {
		return nil, err
	}
	var wait struct{ StatusCode int }
	if err := d.do(ctx, http.MethodPost, "/containers/"+id+"/wait", nil, &wait); err != nil {
		return nil, err
	}
	out, err := d.output(ctx, id, wait.StatusCode == 0)
	if err != nil {
		return nil, err
	}
	if wait.StatusCode != 0 {
		return nil, scanError(wait.StatusCode, out)
	}
	return out, nil
}

// pullOnce baixa a imagem se ela não está guardada.
func (d *Docker) pullOnce(ctx context.Context, image string) error {
	err := d.do(ctx, http.MethodGet, "/images/"+image+"/json", nil, nil)
	if !errors.Is(err, ErrNotFound) {
		return err
	}
	name, digest, _ := strings.Cut(image, "@")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.base+"/images/create?fromImage="+url.QueryEscape(name)+"&tag="+url.QueryEscape(digest), nil)
	if err != nil {
		return err
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return fmt.Errorf("baixando o verificador: %w", err)
	}
	defer resp.Body.Close()
	// A falha no meio vem no fluxo: o que decide é a imagem estar lá no fim.
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		return fmt.Errorf("baixando o verificador: %w", err)
	}
	if err := d.do(ctx, http.MethodGet, "/images/"+image+"/json", nil, nil); err != nil {
		return fmt.Errorf("baixando o verificador: %d %w", resp.StatusCode, err)
	}
	return nil
}

// output lê o que o contêiner escreveu, só na saída normal ou em tudo. O fluxo vem em
// quadros: um byte com o canal, três vazios e o tamanho.
func (d *Docker) output(ctx context.Context, id string, stdoutOnly bool) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.base+"/containers/"+id+"/logs?stdout=1&stderr="+strconv.FormatBool(!stdoutOnly), nil)
	if err != nil {
		return nil, err
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("lendo a saída do verificador: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("lendo a saída do verificador: %d", resp.StatusCode)
	}
	out := &limitedBuffer{max: scanOutputLimit}
	header := make([]byte, 8)
	for {
		if _, err := io.ReadFull(resp.Body, header); errors.Is(err, io.EOF) {
			return out.Bytes(), nil
		} else if err != nil {
			return nil, fmt.Errorf("lendo a saída do verificador: %w", err)
		}
		if _, err := io.CopyN(out, resp.Body, int64(binary.BigEndian.Uint32(header[4:]))); err != nil {
			return nil, fmt.Errorf("lendo a saída do verificador: %w", err)
		}
	}
}
