#!/usr/bin/env bash
# Records the worker outcome with its durable report, then signals the channel.
#   agentops-finish.sh --status completed|blocked|failed --report FILE [--task T --attempt N] [--exit-code N] [--source-session ID]
. "$(dirname "$0")/agentops-lib.sh"

TASK=${AGENTOPS_TASK:-} ATTEMPT=${AGENTOPS_ATTEMPT:-} STATUS= REPORT= EXIT= SOURCE=
while [ $# -gt 0 ]; do
	[ $# -ge 2 ] || die "missing value"
	case $1 in
	--task) TASK=$2 ;;
	--attempt) ATTEMPT=$2 ;;
	--status) STATUS=$2 ;;
	--report) REPORT=$2 ;;
	--exit-code) EXIT=$2 ;;
	--source-session) SOURCE=$2 ;;
	*) die "unknown option" ;;
	esac
	shift 2
done
label "$TASK"
label "$ATTEMPT"
case $STATUS in completed | blocked | failed) ;; *) die "status must be completed, blocked or failed" ;; esac
[ -f "$REPORT" ] && [ -s "$REPORT" ] || die "a non-empty report file is required"

state_file
who
lock
current=$(get state)
case $current in completed | blocked | failed)
	[ "$current" = "$STATUS" ] || die "already finished as $current; use a new attempt" 1
	;;
esac
SOURCE=${SOURCE:-$(session_id)}
# The report stays on disk: only its size is recorded.
ev emit --kind "worker.$STATUS" --origin script --report-bytes "$(($(wc -c <"$REPORT")))" \
	${EXIT:+--exit-code "$EXIT"} ${SOURCE:+--source-session "$SOURCE"} "${WHO[@]}" >/dev/null
echo "report=$(realpath "$REPORT")" >>"$STATE"
set_state "$STATUS"
unlock
tmux wait-for -S "$CHANNEL" || echo "warning: channel not signalled; the state file is authoritative" >&2
echo "state=$STATUS"
