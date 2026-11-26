#!/usr/bin/env bash
# Waits for a worker without any LLM. The state file is authoritative, so a
# finish before or during the wait is seen alike.
#   agentops-wait.sh --task T --attempt N --timeout SECONDS
# Exit: 0 completed, 10 blocked, 11 failed, 12 wait timeout, 13 pane closed
# without report (1/2/3: error, usage, not authorized).
. "$(dirname "$0")/agentops-lib.sh"

TASK= ATTEMPT= TIMEOUT=
while [ $# -gt 0 ]; do
	[ $# -ge 2 ] || die "missing value"
	case $1 in
	--task) TASK=$2 ;;
	--attempt) ATTEMPT=$2 ;;
	--timeout) TIMEOUT=$2 ;;
	*) die "unknown option" ;;
	esac
	shift 2
done
label "$TASK"
label "$ATTEMPT"
case $TIMEOUT in '' | *[!0-9]*) die "timeout must be a number of seconds" ;; esac

state_file
who
done_with() {
	echo "state=$1"
	case $1 in completed) exit 0 ;; blocked) exit 10 ;; failed) exit 11 ;; pane_gone) exit 13 ;; esac
}

SECONDS=0
while :; do
	state=$(get state)
	terminal "$state" && done_with "$state"
	pane=$(ev observe --no-record "${WHO[@]}") || exit $?
	if [ "$pane" != pane=pane_alive ]; then
		lock # a finish in progress completes first
		state=$(get state)
		if ! terminal "$state"; then
			ev observe "${WHO[@]}" >/dev/null || exit $?
			set_state pane_gone
			state=pane_gone
		fi
		unlock
		done_with "$state"
	fi
	if [ "$SECONDS" -ge "$TIMEOUT" ]; then
		lock
		state=$(get state)
		terminal "$state" && done_with "$state"
		ev observe --wait-timeout "${WHO[@]}" >/dev/null || exit $?
		set_state timeout # not terminal: the worker may still finish
		echo "state=timeout"
		exit 12
	fi
	sleep 1
done
