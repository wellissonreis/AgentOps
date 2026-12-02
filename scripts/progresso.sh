#!/usr/bin/env bash
# Painel de progresso do AgentOps para um painel tmux. Somente leitura; o que não está
# disponível aparece como "indisponível". Estilo e loop inspirados no progresso.sh do CPlusHub.
#
# Uso: progresso.sh           redesenha a cada 5 s (Ctrl-C sai)
#      progresso.sh --once    imprime uma vez
set -euo pipefail

SCRIPT="$(readlink -f "${BASH_SOURCE[0]}")"
readonly SCRIPT
RAIZ="${SCRIPT%/scripts/*}"
readonly RAIZ
readonly INTERVALO=5
readonly SNAPSHOTS="$HOME/.cache/ai-token-widget/claude_sessions"

# Cores One Dark (24 bits). PROGRESSO_COR: o quadro do loop roda fora do tty e herda a cor.
if { [ -t 1 ] || [ -n "${PROGRESSO_COR:-}" ]; } && [ -z "${NO_COLOR:-}" ]; then
  readonly VERMELHO=$'\033[38;2;224;108;117m' VERDE=$'\033[38;2;152;195;121m' AZUL=$'\033[38;2;97;175;239m'
  readonly LARANJA=$'\033[38;2;209;154;102m' CINZA=$'\033[38;2;92;99;112m' TEXTO=$'\033[38;2;171;178;191m'
  readonly NEGRITO=$'\033[1m' ZERA=$'\033[0m'
else
  readonly VERMELHO="" VERDE="" AZUL="" LARANJA="" CINZA="" TEXTO="" NEGRITO="" ZERA=""
fi

agora() { printf '%(%s)T' -1; }
secao() { printf '\n%s%s%s%s\n' "$CINZA" "$NEGRITO" "$1" "$ZERA"; }
vazio() { printf ' %s%s%s\n' "$CINZA" "$1" "$ZERA"; }
repetir() { local i; for ((i = 0; i < $2; i++)); do printf '%s' "$1"; done; }
# barra <cheios> <total> <cor>
barra() { printf '[%s%s%s%s]' "$3" "$(repetir █ "$1")" "$ZERA" "$(repetir ░ $(($2 - $1)))"; }

duracao_curta() {
  local s="$1"
  if [ "$s" -lt 60 ]; then echo "${s}s"
  elif [ "$s" -lt 3600 ]; then echo "$((s / 60))m"
  else echo "$((s / 3600))h$(((s % 3600) / 60))m"; fi
}

# linha_barra <rótulo> <feitas> <total>
linha_barra() {
  local cheio=0 pct=0
  if [ "$3" -gt 0 ]; then cheio=$(($2 * 20 / $3)) pct=$(($2 * 100 / $3)); fi
  printf ' %-12s %s %3d%% %s%d/%d%s\n' "$1" "$(barra "$cheio" 20 "$VERDE")" "$pct" "$CINZA" "$2" "$3" "$ZERA"
}

secao_fichas() {
  local arq="$RAIZ/specs/STATUS.md" id estado n i abertas=""
  local feitas=0 total=0
  local -a nomes=("M1 AO-00..05" "M2 AO-06..10" "M3 AO-11..12" "M4 AO-13..16" "M5 AO-20..22")
  local -a de=(0 6 11 13 20) ate=(5 10 12 16 22) mf=(0 0 0 0 0) mt=(0 0 0 0 0)
  secao "FICHAS"
  [ -r "$arq" ] || { vazio "indisponível"; return 0; }
  while IFS='|' read -r _ id estado _; do
    id="${id//[[:space:]]/}" estado="${estado//[[:space:]]/}"
    case "$estado" in TODO | DOING | BLOCKED | DONE | FAILED) ;; *) continue ;; esac
    total=$((total + 1))
    [ "$estado" != DONE ] || feitas=$((feitas + 1))
    case "$estado" in
      DOING) abertas+=" ${AZUL}● $id DOING${ZERA}"$'\n' ;;
      BLOCKED) abertas+=" ${VERMELHO}⊘ $id BLOCKED${ZERA}"$'\n' ;;
    esac
    [[ "$id" =~ ^AO-([0-9]+)$ ]] || continue
    n=$((10#${BASH_REMATCH[1]}))
    for i in 0 1 2 3 4; do
      [ "$n" -ge "${de[i]}" ] && [ "$n" -le "${ate[i]}" ] || continue
      mt[i]=$((mt[i] + 1))
      [ "$estado" != DONE ] || mf[i]=$((mf[i] + 1))
    done
  done <"$arq"
  linha_barra TOTAL "$feitas" "$total"
  for i in 0 1 2 3 4; do linha_barra "${nomes[i]}" "${mf[i]}" "${mt[i]}"; done
  if [ -n "$abertas" ]; then printf '%s' "$abertas"; else vazio "nenhuma DOING/BLOCKED"; fi
}

# PID do claude no painel: o próprio processo do painel ou um descendente.
pid_claude() {
  local p="$1" filho
  if [ "$(cat "/proc/$p/comm" 2>/dev/null)" = claude ]; then echo "$p"; return 0; fi
  for filho in $(pgrep -P "$p" 2>/dev/null); do
    pid_claude "$filho" && return 0
  done
  return 1
}

# Localiza o executável Codex ou seu processo Node entre os descendentes do painel.
pid_codex() {
  local p="$1" filho comm linha
  comm="$(cat "/proc/$p/comm" 2>/dev/null || true)"
  if [ "$comm" = codex ]; then echo "$p"; return 0; fi
  if [ "$comm" = node ]; then
    linha="$(tr "\0" " " <"/proc/$p/cmdline" 2>/dev/null || true)"
    if [[ "$linha" =~ (^|[/[:space:]])codex([[:space:]]|$) ]] || [[ "$linha" =~ /codex(/|\.js([[:space:]]|$)) ]]; then echo "$p"; return 0; fi
  fi
  for filho in $(pgrep -P "$p" 2>/dev/null); do
    pid_codex "$filho" && return 0
  done
  return 1
}

# Brief mais recente sem relatório .json (o .json vazio é o redirecionamento de quem ainda roda).
brief_pendente() {
  local f nome melhor=""
  for f in "$RAIZ"/.agentops/briefs/*.md; do
    [ -f "$f" ] || continue
    nome="${f##*/}"
    [ ! -s "$RAIZ/.agentops/reports/${nome%.md}.json" ] || continue
    ! grep -q '"turn.completed"' "$RAIZ/.agentops/reports/${nome%.md}.jsonl" 2>/dev/null || continue
    [ -n "$melhor" ] && [ ! "$f" -nt "$melhor" ] || melhor="$f"
  done
  [ -z "$melhor" ] || { nome="${melhor##*/}"; echo "${nome%.md}"; }
}

secao_workers() {
  local painel pid cmd cwd cpid args ficha brief tempo achou=0 a headless tipo modelo
  secao "WORKERS"
  while IFS=$'\t' read -r painel pid cmd cwd; do
    case "$cmd" in claude|codex|node|sh|bash|zsh) ;; *) continue ;; esac
    [ "$cwd" = "$RAIZ" ] || [[ "$cwd" == "$RAIZ"/* ]] || continue
    ficha="" headless=0 args="" tempo="—" tipo="$cmd" modelo="" proximo=0
    if [ "$cmd" = node ] || [ "$cmd" = codex ] || [ "$cmd" = sh ] || [ "$cmd" = bash ] || [ "$cmd" = zsh ]; then
      cpid="$(pid_codex "$pid")" || continue
      args="$(tr "\0" " " <"/proc/$cpid/cmdline" 2>/dev/null || true)"
      tipo=codex
    fi
    achou=1
    if [ "$tipo" = claude ] && cpid="$(pid_claude "$pid")"; then
      while IFS= read -r -d '' a; do
        [ "$a" != -p ] && [ "$a" != --print ] || headless=1
        args+="$a "
      done 2>/dev/null <"/proc/$cpid/cmdline" || true
    fi
    if [ "$tipo" = codex ]; then
      if [[ "$args" =~ ID:?\ +([A-Z][A-Za-z0-9._-]*[A-Za-z0-9]) ]]; then ficha="${BASH_REMATCH[1]}"; else ficha="$(brief_pendente)"; fi
      if [[ "$args" =~ (^|[[:space:]])(-m|--model)[[:space:]=]+([^[:space:]]+) ]]; then modelo=" ${BASH_REMATCH[3]}"; fi
    elif [[ "$args" =~ ID:\ *([A-Z][A-Za-z0-9._-]*[A-Za-z0-9]) ]]; then
      ficha="${BASH_REMATCH[1]}"
    elif [[ "$args" =~ briefs/([A-Za-z0-9._-]+)\.md ]]; then
      ficha="${BASH_REMATCH[1]}"
    elif [ "$headless" = 1 ]; then
      ficha="$(brief_pendente)"
    fi
    brief="$RAIZ/.agentops/briefs/$ficha.md"
    [ -z "$ficha" ] || [ ! -f "$brief" ] || tempo="$(duracao_curta $(($(agora) - $(stat -c %Y "$brief"))))"
    [ -n "$ficha" ] || { if [ "$tipo" = claude ]; then ficha="Tech Lead"; else ficha="(sem ficha)"; fi; }
    printf ' %s●%s %-14s %s%-12s%s %6s %s%s\n' "$AZUL" "$ZERA" "$ficha" "$CINZA" "$painel" "$ZERA" "$tempo" "$tipo" "$modelo"
  done < <(tmux list-panes -a -F $'#{session_name}:#{window_index}.#{pane_index}\t#{pane_pid}\t#{pane_current_command}\t#{pane_current_path}' 2>/dev/null || true)
  [ "$achou" = 1 ] || vazio "nenhum painel claude/codex neste repo"
}

# Saída: linhas "R|marca|nome|min|tokens|usd" (6 mais recentes) e uma "T|n|usd|tokens" do dia.
readonly PY_RELATORIOS='
import datetime, glob, json, os, sys
reports = sys.argv[1]
briefs = os.path.join(os.path.dirname(reports), "briefs")
itens = []
for f in glob.glob(os.path.join(glob.escape(reports), "*.json")):
    nome = os.path.basename(f)[:-5]
    if ".try" in nome: continue
    try:
        m = os.path.getmtime(f)
        with open(f, encoding="utf-8") as entrada: d = json.load(entrada)
        usd = float(d.get("total_cost_usd") or 0)
        tok = int((d.get("usage") or {}).get("output_tokens") or 0)
        minutos = "%.1f" % (float(d.get("duration_ms") or 0) / 60000)
        erro = bool(d.get("is_error") or d.get("api_error") or d.get("api_error_status"))
    except (OSError, ValueError, TypeError, AttributeError):
        continue
    itens.append((m, nome, minutos, tok, usd, erro))
for f in glob.glob(os.path.join(glob.escape(reports), "*.jsonl")):
    nome = os.path.basename(f)[:-6]
    if ".try" in nome: continue
    try:
        m = os.path.getmtime(f)
        eventos = []
        with open(f, encoding="utf-8") as entrada:
            for linha in entrada:
                try: eventos.append(json.loads(linha))
                except ValueError: continue
        concluidos = [e for e in eventos if isinstance(e, dict) and e.get("type") == "turn.completed"]
        falhou = any(isinstance(e, dict) and e.get("type") == "turn.failed" for e in eventos)
        try:
            with open(os.path.join(reports, nome + ".md"), encoding="utf-8") as relatorio: estado = relatorio.read().lstrip()
        except OSError: estado = ""
        if falhou or estado.startswith(("BLOCKED", "FAILED")): erro = True
        elif concluidos and estado.startswith("DONE"): erro = False
        else: continue
        tok = int((concluidos[-1].get("usage") or {}).get("output_tokens") or 0) if concluidos else 0
        try: minutos = "~%.1f" % (max(0, m - os.path.getmtime(os.path.join(briefs, nome + ".md"))) / 60)
        except OSError: minutos = "—"
        itens.append((m, nome, minutos, tok, None, erro))
    except (OSError, ValueError, TypeError, AttributeError):
        continue
itens.sort(key=lambda item: item[0], reverse=True)
for m, nome, minutos, tok, usd, erro in itens[:6]:
    print("R|%d|%s|%s|%.1f|%s" % (erro, nome, minutos, tok / 1000, "—" if usd is None else "%.2f" % usd))
hoje = datetime.date.today()
dia = [i for i in itens if datetime.date.fromtimestamp(i[0]) == hoje]
print("T|%d|%.2f|%.1f" % (len(dia), sum(i[4] or 0 for i in dia), sum(i[3] for i in dia) / 1000))
'

secao_execucoes() {
  local tipo a b c d e saida marca
  secao "EXECUÇÕES RECENTES"
  saida="$(python3 -I -B -c "$PY_RELATORIOS" "$RAIZ/.agentops/reports" 2>/dev/null)" || { vazio "indisponível"; return 0; }
  while IFS='|' read -r tipo a b c d e; do
    if [ "$tipo" = R ]; then
      if [ "$a" = 0 ]; then marca="${VERDE}✓"; else marca="${VERMELHO}✗"; fi
      printf ' %s%s %s%-18s%s %6smin %7sk out  US$ %s\n' "$marca" "$ZERA" "$TEXTO" "$b" "$ZERA" "$c" "$d" "$e"
    else
      printf ' %shoje%s US$ %s · %sk tokens out · %s execuções\n' "$CINZA" "$ZERA" "$b" "$c" "$a"
    fi
  done <<<"$saida"
}

readonly PY_LIMITES='
import json, sys
d = json.load(open(sys.argv[1]))
em = int(d.get("updated_at") or 0)
for w in d.get("windows") or []:
    print("%s|%d|%d|%d" % (w["name"], w["used_pct"], w.get("reset_at") or 0, em))
'

secao_limites() {
  local f novo="" saida nome pct reset em cor cheio quando agora_s idade=0
  secao "LIMITES"
  for f in "$SNAPSHOTS"/*.json; do
    [ -f "$f" ] || continue
    [ -n "$novo" ] && [ ! "$f" -nt "$novo" ] || novo="$f"
  done
  [ -n "$novo" ] && saida="$(python3 -I -B -c "$PY_LIMITES" "$novo" 2>/dev/null)" && [ -n "$saida" ] ||
    { vazio "indisponível"; return 0; }
  agora_s="$(agora)"
  while IFS='|' read -r nome pct reset em; do
    cheio=$((pct / 10))
    [ "$cheio" -le 10 ] || cheio=10
    if [ "$pct" -ge 90 ]; then cor="$VERMELHO"; elif [ "$pct" -ge 70 ]; then cor="$LARANJA"; else cor="$AZUL"; fi
    quando=""
    if [ "$reset" -gt "$agora_s" ]; then quando="  ${CINZA}reinicia $(date -d "@$reset" '+%d/%m %H:%M')${ZERA}"; fi
    printf ' limite %-3s %s %3d%%%s\n' "$nome" "$(barra "$cheio" 10 "$cor")" "$pct" "$quando"
    idade=$((agora_s - em))
  done <<<"$saida"
  [ "$idade" -le 900 ] || vazio "(limites lidos há $(duracao_curta "$idade"))"
}

# app <nome> <url>
app() {
  local estado="${VERMELHO}✗ fora"
  ! curl -s -o /dev/null --noproxy '*' --max-time 1 "$2" || estado="${VERDE}✓ no ar"
  printf ' %-10s %s%s %s%s%s\n' "$1" "$estado" "$ZERA" "$CINZA" "$2" "$ZERA"
}

secao_sistema() {
  local carga nucleos
  read -r carga _ </proc/loadavg
  nucleos="$(nproc)"
  secao "SISTEMA"
  printf ' carga %s/%s núcleos %s·%s memória %s GiB\n' "$carga" "$nucleos" "$CINZA" "$ZERA" \
    "$(awk '/^MemTotal:/ { t = $2 } /^MemAvailable:/ { d = $2 } END { printf "%.1f/%.1f", (t - d) / 1048576, t / 1048576 }' /proc/meminfo)"
}

quadro() {
  printf ' %s%s◆ AgentOps%s %s· progresso · %(%H:%M:%S)T%s\n' "$AZUL" "$NEGRITO" "$ZERA" "$CINZA" -1 "$ZERA"
  secao_fichas
  secao_workers
  secao_execucoes
  secao_limites
  secao "APPS"
  app dashboard http://127.0.0.1:8787
  app "página " http://127.0.0.1:8080
  secao_sistema
}

vivo() {
  local frame
  # Painel estreito: sem quebra automática de linha, o excesso é cortado na borda.
  printf '\033[?7l'
  trap 'printf "\033[?7h"' EXIT
  trap 'exit 0' INT TERM
  printf '\033[H\033[2J'
  while :; do
    # Cada ciclo relê o próprio script: mudança no arquivo vale no ciclo seguinte.
    frame="$(PROGRESSO_COR="${VERMELHO:+1}" bash "$SCRIPT" --once 2>&1 || true)"
    # Cursor no topo e limpa o resto: sem piscar entre quadros.
    printf '\033[H%s\n\033[J' "${frame//$'\n'/$'\033[K\n'}"
    printf '%satualizado %(%H:%M:%S)T · a cada %ss · Ctrl-C sai%s\033[K' "$CINZA" -1 "$INTERVALO" "$ZERA"
    sleep "$INTERVALO"
  done
}

case "${1:-}" in
  "") vivo ;;
  --once) quadro ;;
  *) echo "uso: progresso.sh [--once]" >&2; exit 1 ;;
esac
