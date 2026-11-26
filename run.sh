#!/usr/bin/env bash
# Atalhos locais do AgentOps: build, import, export, collect, doctor e serve.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")"
export PATH="$HOME/.local/go/bin:$HOME/.local/bin:$PATH"

C=.agentops/config.json
URL=http://127.0.0.1:8787/

usage() {
  cat <<'EOF'
uso: ./run.sh [comando] [argumentos]

  (sem comando)          build se necessário, import e serve em primeiro plano
  build                  npm build do web/ e go build -o agentops
  import                 importa eventos novos
  export [periodo]       export compacto em .agentops/exports (padrão: yesterday)
  collect                coleta contínua em primeiro plano
  doctor                 diagnóstico da configuração
  help                   esta ajuda
EOF
}

build() {
  if [ ! -d web/node_modules ]; then
    (cd web && npm install)
  fi
  (cd web && npm run build)
  go build -o agentops ./cmd/agentops
}

needs_build() {
  [ ! -x agentops ] && return 0
  [ -n "$(find cmd internal web/src -type f -name '*.go' -newer agentops -print -quit)" ] && return 0
  [ -n "$(find web/src -type f -newer agentops -print -quit)" ] && return 0
  return 1
}

start() {
  if curl -s -o /dev/null --max-time 2 "$URL"; then
    echo "A porta 8787 já está respondendo; dashboard já ativo em $URL"
    exit 0
  fi
  if needs_build; then
    build
  fi
  ./agentops import --config "$C"
  echo "Dashboard: $URL (Ctrl+C para parar)"
  exec ./agentops serve --config "$C" --web web/dist
}

cmd="${1:-start}"
[ $# -gt 0 ] && shift

case "$cmd" in
  start)   start ;;
  build)   build ;;
  import)  exec ./agentops import --config "$C" "$@" ;;
  export)  exec ./agentops export --config "$C" --period "${1:-yesterday}" --out .agentops/exports ;;
  collect) exec ./agentops collect --config "$C" "$@" ;;
  doctor)  exec ./agentops doctor --config "$C" "$@" ;;
  help|-h|--help) usage ;;
  *) echo "comando desconhecido: $cmd" >&2; usage >&2; exit 2 ;;
esac
