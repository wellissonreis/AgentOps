#!/usr/bin/env bash
# Opens an identified worker pane and records worker.dispatched.
#   agentops-launch.sh --task T --attempt N --agent NAME --runner claude|codex --model M \
#     --tmux-session S --cwd DIR [--window worker] [-- RUNNER_ARGS...]
. "$(dirname "$0")/agentops-lib.sh"

TASK= ATTEMPT= AGENT= RUNNER= MODEL= SESSION= CWD= WINDOW=worker
while [ $# -gt 0 ]; do
	[ "$1" = -- ] && { shift; break; }
	[ $# -ge 2 ] || die "missing value"
	case $1 in
	--task) TASK=$2 ;;
	--attempt) ATTEMPT=$2 ;;
	--agent) AGENT=$2 ;;
	--runner) RUNNER=$2 ;;
	--model) MODEL=$2 ;;
	--tmux-session) SESSION=$2 ;;
	--cwd) CWD=$2 ;;
	--window) WINDOW=$2 ;;
	*) die "unknown option" ;;
	esac
	shift 2
done
for v in "$TASK" "$ATTEMPT" "$AGENT" "$MODEL" "$SESSION" "$WINDOW"; do label "$v"; done
for a in "$@"; do
	case $a in
	--dangerously* | --allow-dangerously* | --yolo | *bypassPermissions*) die "security bypass flags are not accepted" ;;
	esac
done
# Claude runs only through claude2; there is no fallback.
case $RUNNER in
claude) CMD=claude2 PROVIDER=claude ACCOUNT=claude2 ;;
codex) CMD=codex PROVIDER=codex ACCOUNT=codex ;;
*) die "runner must be claude or codex" ;;
esac
CMD_PATH=$(command -v "$CMD") || die "$CMD is not available" 1
CWD=$(cd "$CWD" && pwd -P) || die "cwd is not a directory"
case $CWD in *$'\n'*) die "cwd contains a newline" ;; esac

ev check --cwd "$CWD" --provider "$PROVIDER" --account "$ACCOUNT" --tmux-session "$SESSION" >/dev/null || exit $?

mkdir -p "$STATE_DIR"
STATE_DIR=$(cd "$STATE_DIR" && pwd)
state_file
(set -C; : >"$STATE") 2>/dev/null || die "this task and attempt were already launched; use a new attempt" 1

ENVS=(-e "AGENTOPS_STATE_DIR=$STATE_DIR" -e "AGENTOPS_BIN=$(command -v "$BIN")"
	-e "AGENTOPS_TMUX_SESSIONS=${AGENTOPS_TMUX_SESSIONS:-}" -e "AGENTOPS_TASK=$TASK" -e "AGENTOPS_ATTEMPT=$ATTEMPT")
[ -n "${AGENTOPS_CONFIG:-}" ] && ENVS+=(-e "AGENTOPS_CONFIG=$AGENTOPS_CONFIG")
[ -n "${AGENTOPS_DB:-}" ] && ENVS+=(-e "AGENTOPS_DB=$AGENTOPS_DB")

if tmux list-windows -t "=$SESSION:" -F '#{window_name}' | grep -qxF "$WINDOW"; then
	OPEN=(split-window -d -t "=$SESSION:$WINDOW")
else
	OPEN=(new-window -d -t "=$SESSION:" -n "$WINDOW")
fi
PANE=$(tmux "${OPEN[@]}" -P -F '#{pane_id}' -c "$CWD" "${ENVS[@]}" "$CMD_PATH" --model "$MODEL" "$@") || {
	rm -f "$STATE"
	die "could not open the pane" 1
}
printf '%s\n' "agent=$AGENT" "cwd=$CWD" "provider=$PROVIDER" "account=$ACCOUNT" "pane=$PANE" \
	"tmux_session=$SESSION" "state=dispatched" >"$STATE"

who
ev emit --kind worker.dispatched --origin script --model "$MODEL" "${WHO[@]}" >/dev/null || {
	code=$?
	tmux kill-pane -t "$PANE" 2>/dev/null || true # the pane opened just above
	rm -f "$STATE"
	exit "$code"
}
echo "pane=$PANE channel=$CHANNEL state_file=$STATE"
