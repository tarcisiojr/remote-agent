package provider

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"remote-agents/internal/ids"
)

var _ ImageScanner = (*Kubernetes)(nil)

// CanScan: além do verificador, é preciso o registry, de onde ele lê as imagens.
func (k *Kubernetes) CanScan() bool {
	return k.cfg.Scan.Image != "" && k.cfg.Registry != "" && k.cfg.RegistryIP != ""
}

// ScanImage lê a imagem do registry do cluster, por digest, num pod sem privilégio
// nenhum que só alcança o registry.
func (k *Kubernetes) ScanImage(ctx context.Context, ref string) (ScanReport, error) {
	if !strings.HasPrefix(ref, k.cfg.Registry+"/") {
		return ScanReport{}, errors.New("a imagem não está no registry do cluster, de onde o verificador lê")
	}
	ctx, cancel := context.WithTimeout(ctx, scanTimeout)
	defer cancel()
	k.registry.RLock()
	defer k.registry.RUnlock()
	out, err := k.runScanner(ctx, "scan", true, []string{trivyScript, "scan", "image", "--image-src", "remote", "--insecure", ref}, nil,
		[]object{{"ip": k.cfg.RegistryIP, "hostnames": []string{registryHost(k.cfg.Registry)}}}, scanTimeout)
	if err != nil {
		return ScanReport{}, err
	}
	return parseScan(out)
}

// UpdateScanDB baixa a base num pod à parte, o único que escreve no volume dela.
func (k *Kubernetes) UpdateScanDB(ctx context.Context) (time.Time, error) {
	ctx, cancel := context.WithTimeout(ctx, updateTimeout)
	defer cancel()
	k.registry.RLock()
	defer k.registry.RUnlock()
	aliases, err := k.hostAliases(ctx)
	if err != nil {
		return time.Time{}, err
	}
	env := k.cfg.Scan.updateEnv(false)
	if strings.HasPrefix(k.cfg.Scan.DBRepository, k.cfg.Registry+"/") && k.cfg.Registry != "" {
		// Entregue pela instalação no registry do cluster, que não tem TLS.
		env = k.cfg.Scan.updateEnv(true)
		env["NO_PROXY"] = registryHost(k.cfg.Registry)
		aliases = append(aliases, object{"ip": k.cfg.RegistryIP, "hostnames": []string{registryHost(k.cfg.Registry)}})
	}
	out, err := k.runScanner(ctx, "scan-db", false, []string{updateScript}, env, aliases, updateTimeout)
	if err != nil {
		return time.Time{}, err
	}
	return scanDBDate(out)
}

// runScanner roda o script num pod descartável e devolve a saída dele. role diz à
// rede do cluster o que o pod alcança.
func (k *Kubernetes) runScanner(ctx context.Context, role string, readOnly bool, cmd []string, env map[string]string, aliases []object, limit time.Duration) ([]byte, error) {
	name := "ra-" + role + "-" + ids.Hex(5)
	vars := []object{{"name": "HOME", "value": "/tmp"}}
	for _, item := range envList(env) {
		key, value, _ := strings.Cut(item, "=")
		vars = append(vars, object{"name": key, "value": value})
	}
	container := object{
		"name": builderName, "image": k.cfg.Scan.Image, "imagePullPolicy": "IfNotPresent", "workingDir": "/tmp",
		"command": append([]string{"sh", "-c"}, cmd...), "env": vars,
		"volumeMounts": []object{{"name": "db", "mountPath": "/db", "readOnly": readOnly}, {"name": "tmp", "mountPath": "/tmp"}},
		"resources": object{
			"requests": object{"cpu": "100m", "memory": "256Mi"},
			"limits":   object{"cpu": "1", "memory": "2Gi", "ephemeral-storage": agentScratch},
		},
	}
	pod := k.podSpec(container, []object{claimVolume("db", k.cfg.Scan.Volume), {"name": "tmp", "emptyDir": object{"sizeLimit": agentScratch}}})
	container["securityContext"].(object)["readOnlyRootFilesystem"] = true
	pod["restartPolicy"] = "Never"
	pod["activeDeadlineSeconds"] = int(limit.Seconds())
	pod["hostAliases"] = aliases
	pod["dnsPolicy"] = "None"
	pod["dnsConfig"] = object{"nameservers": []string{"127.0.0.1"}}
	err := k.do(ctx, http.MethodPost, k.core("pods", ""), object{
		"apiVersion": "v1", "kind": "Pod",
		"metadata": object{"name": name, "labels": map[string]string{labelPrefix + role: "true"}}, "spec": pod,
	}, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = k.do(context.WithoutCancel(ctx), http.MethodDelete, k.core("pods", name), nil, nil) }()
	if err := k.waitBuilder(ctx, name, false); err != nil {
		return nil, err
	}
	out := &limitedBuffer{max: scanOutputLimit}
	if err := k.followLog(ctx, name, out); err != nil {
		return nil, err
	}
	code, _, err := k.builderExit(ctx, name)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, scanError(code, out.Bytes())
	}
	return out.Bytes(), nil
}
