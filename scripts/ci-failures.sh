#!/bin/sh
# Mostra na página da execução, que é pública, quais testes falharam: ler os logs
# do GitHub exige uma conta. Uso: ci-failures.sh TÍTULO ARQUIVO
set -eu
echo "::error title=$1::$(sed 's/\x1b\[[0-9;]*m//g' "$2" |
  grep -E '^ *--- FAIL|^ +[A-Za-z0-9_]+_test\.go:[0-9]+:|^FAIL|^panic:|DATA RACE|^cobertura|^ *(FAIL|×|AssertionError|Error:) ' |
  cut -c1-300 | head -40 | sed 's/%/%25/g; s/$/%0A/' | tr -d '\r\n')"
