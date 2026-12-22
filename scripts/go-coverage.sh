#!/bin/sh
# Confere a cobertura do código Go de produção num perfil do go test.
# Uso: go-coverage.sh PERFIL MÍNIMO [avisa]
#
# Com -coverpkg, cada pacote de teste repete os blocos: vale o que qualquer um
# deles executou. Os pacotes auxiliares de teste ficam de fora da conta.
set -eu
export LC_ALL=C # ponto decimal, qualquer que seja o idioma da máquina
awk -v min="$2" -v warn="${3:-}" '
NR > 1 {
  count = $NF; size = $(NF-1); block = $1
  package = block; sub(/\/[^\/]*$/, "", package)
  if (package ~ /\/(storetest|cptest|authtest)$/) next
  if (!(block in statements)) { statements[block] = size; owner[block] = package }
  if (count > 0) hit[block] = 1
}
END {
  for (b in statements) {
    total += statements[b]
    if (b in hit) covered += statements[b]; else missing[owner[b]] += statements[b]
  }
  if (!total) { print "cobertura Go: o perfil está vazio"; exit 1 }
  percent = 100 * covered / total
  printf "cobertura Go de produção: %.2f%% (mínimo %s%%)\n", percent, min
  if (percent >= min) exit 0
  for (p in missing) printf "  %4d instruções sem teste em %s\n", missing[p], p | "sort -rn | head -12"
  close("sort -rn | head -12")
  if (warn) { print "aviso: sem o Postgres de teste, a cobertura não reprova"; exit 0 }
  exit 1
}' "$1"
