#!/bin/sh
# Mostra na página da execução, que é pública, o que falhou: ler os logs do GitHub
# exige uma conta. São os testes reprovados ou, sem nenhum, o fim da saída.
# Uso: ci-failures.sh TÍTULO ARQUIVO
set -eu
plain="$(sed 's/\x1b\[[0-9;]*m//g' "$2")"
failures="$(printf '%s\n' "$plain" |
  grep -E '^ *--- FAIL|^ +[A-Za-z0-9_]+_test\.go:[0-9]+:|^FAIL|^panic:|DATA RACE|^cobertura|^ *(FAIL|×|[A-Za-z]*Error:|ERROR:) |Unhandled |This error originated' || true)"
printf '%s\n' "${failures:-$(printf '%s\n' "$plain" | tail -n 20)}" | cut -c1-300 | head -40 |
  sed 's/%/%25/g; s/$/%0A/' | tr -d '\r\n' | sed "s/^/::error title=$1::/"
echo
