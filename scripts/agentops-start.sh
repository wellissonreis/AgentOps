#!/usr/bin/env bash
# Run by the worker as its first action: records worker.started.
#   agentops-start.sh [--task T --attempt N] [--source-session ID]
. "$(dirname "$0")/agentops-lib.sh"

TASK=${AGENTOPS_TASK:-} ATTEMPT=${AGENTOPS_ATTEMPT:-} SOURCE=
while [ $# -gt 0 ]; do
	[ $# -ge 2 ] || die "missing value"
	case $1 in
	--task) TASK=$2 ;;
	--attempt) ATTEMPT=$2 ;;
	--source-session) SOURCE=$2 ;;
	*) die "unknown option" ;;
	esac
	shift 2
done
label "$TASK"
label "$ATTEMPT"

state_file
who
lock
current=$(get state)
case $current in completed | blocked | failed) die "already finished as $current; use a new attempt" 1 ;; esac
SOURCE=${SOURCE:-$(session_id)}
ev emit --kind worker.started --origin script ${SOURCE:+--source-session "$SOURCE"} "${WHO[@]}" >/dev/null
set_state started
unlock
echo "state=started"
