#!/usr/bin/env sh
# Item 7.4: 5 tentativas de login por minuto por IP. ⚠️ Rodar POR ÚLTIMO: depois
# disso o seu IP fica 1 minuto sem conseguir logar.
set -eu
. deploy/local/demo/lib.sh
titulo "7 logins seguidos com senha errada"
for i in 1 2 3 4 5 6 7; do
  curl -s -o /dev/null -w "  tentativa $i: HTTP %{http_code}\n" -X POST "$API/auth/login" \
    -H 'Content-Type: application/json' -d '{"email":"admin@mtv.com.br","password":"errada"}'
done
