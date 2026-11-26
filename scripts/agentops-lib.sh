# Shared helpers of the opt-in instrumentation scripts. Source, do not run.
set -euo pipefail
umask 077

die() { echo "error: $1" >&2; exit "${2:-2}"; }

STATE_DIR=${AGENTOPS_STATE_DIR:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)/.agentops/run}
BIN=${AGENTOPS_BIN:-agentops}

label() {
	case $1 in
	'' | .* | -* | *[!A-Za-z0-9_.-]*) die "task, attempt, agent and session must be short labels" ;;
	esac
}

# ev ACTION ARGS... runs "agentops event".
ev() {
	local action=$1
	shift
	"$BIN" event "$action" ${AGENTOPS_DB:+--db "$AGENTOPS_DB"} "$@"
}

state_file() { STATE=$STATE_DIR/${TASK}__${ATTEMPT}.state; CHANNEL=agentops-$TASK-$ATTEMPT; }

get() { sed -n "s/^$1=//p" "$STATE" | tail -n 1; }

terminal() { case $1 in completed | blocked | failed | pane_gone) return 0 ;; esac; return 1; }

# set_state VALUE: atomic replace; the caller holds the lock.
set_state() {
	{ grep -v '^state=' "$STATE"; echo "state=$1"; } >"$STATE.tmp"
	mv "$STATE.tmp" "$STATE"
}

lock() { exec 9>"$STATE.lock"; flock -w 30 9 || die "state is locked" 1; }
unlock() { exec 9>&-; }

# who fills the identity arguments from the state file.
who() {
	[ -f "$STATE" ] || die "no launch recorded for this task and attempt"
	WHO=(--task "$TASK" --attempt "$ATTEMPT" --agent "$(get agent)" --cwd "$(get cwd)"
		--provider "$(get provider)" --account "$(get account)" --pane "$(get pane)"
		--tmux-session "$(get tmux_session)")
}

# session_id prints the harness session of the caller, or nothing. The
# environment is trusted only inside the worker's own pane, so that whoever
# finishes on a worker's behalf is never attributed.
session_id() {
	local id=
	[ "${TMUX_PANE:-}" = "$(get pane)" ] && [ "${AGENTOPS_TASK:-}" = "$TASK" ] &&
		[ "${AGENTOPS_ATTEMPT:-}" = "$ATTEMPT" ] || return 0
	case $(get provider) in
	claude) id=${CLAUDE_CODE_SESSION_ID:-} ;;
	codex) id=${CODEX_THREAD_ID:-} ;;
	esac
	case $id in '' | .* | -* | *[!A-Za-z0-9_.-]*) return 0 ;; esac
	[ "${#id}" -le 64 ] && echo "$id"
	return 0
}
