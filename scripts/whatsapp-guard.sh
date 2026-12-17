#!/bin/sh
# whatsapp-guard.sh: start a command, typically an AI agent, in a macOS
# sandbox that cannot read or write WhatsApp's files. See docs/guard.md.
#
#   scripts/whatsapp-guard.sh claude --model opus
#
# Exit codes: the command's own code once it has started; 2 for a usage
# error; 125 when the guard cannot be set up; 127 when the command is not
# found. Nothing is started unless the guard is in place. Messages never
# contain paths or arguments.

set -u

sandbox=/usr/bin/sandbox-exec

# fail CODE MESSAGE
fail() {
	printf 'whatsapp-guard: %s\n' "$2" >&2
	exit "$1"
}

usage() {
	cat <<'EOF'
usage: whatsapp-guard.sh [--allow-terminal-control] [--] command [argument ...]

Starts the command in a macOS sandbox that cannot read or write WhatsApp's
folders or the private copies a running whts makes. The command's arguments,
input, terminal and exit code pass through unchanged.

  --allow-terminal-control  do not block the tmux or Rex socket named by
                            TMUX or REX_SERVER
  -h, --help                show this help

See docs/guard.md in the whts repository.
EOF
}

allow_terminal=0
while [ $# -gt 0 ]; do
	case $1 in
	--allow-terminal-control)
		allow_terminal=1
		shift
		;;
	-h | --help)
		usage
		exit 0
		;;
	--)
		shift
		break
		;;
	-*) fail 2 "unknown option; see --help" ;;
	*) break ;;
	esac
done
[ $# -gt 0 ] || fail 2 "no command given; see --help"
case $1 in
'' | -*) fail 2 "the command must be a name or a path; see --help" ;;
esac

# Codex runs every command in its own sandbox, and macOS cannot start one
# sandbox inside another.
name=$(printf '%s' "${1##*/}" | tr '[:upper:]' '[:lower:]')
if [ "$name" = codex ]; then
	fail 2 "Codex cannot run inside this guard; nothing was started; docs/guard.md has a Codex permission profile instead"
fi

[ "$(uname -s 2>/dev/null)" = Darwin ] || fail 125 "this guard runs on macOS only; nothing was started"
[ -x "$sandbox" ] || fail 125 "sandbox-exec is missing; nothing was started"
command -v "$1" >/dev/null 2>&1 || fail 127 "command not found; nothing was started"

# resolve DIR: set $resolved to DIR with every symlink resolved; fails if
# DIR is not a directory. The sandbox matches resolved paths only. The
# trailing "." keeps a path that ends in a newline intact.
resolve() {
	resolved=$(cd -P -- "$1" 2>/dev/null && pwd -P && echo .) || return 1
	resolved=${resolved%?.}
}

# quote WORD: set $quoted to WORD in single quotes, safe to pass to eval.
quote() {
	rest=$1
	quoted=
	while :; do
		case $rest in
		*\'*)
			quoted=$quoted${rest%%\'*}"'\\''"
			rest=${rest#*\'}
			;;
		*)
			quoted="'$quoted$rest'"
			return
			;;
		esac
	done
}

# Every path reaches the profile as a -D parameter, never as profile text,
# so a quote, space or parenthesis in a path cannot change the rules.
params=
rules=
count=0
param() {
	key=P$count
	count=$((count + 1))
	quote "$key=$1"
	params="$params -D $quoted"
}

# deny_names DIR PREFIX: deny every entry of DIR whose name starts with
# PREFIX, and everything below it.
deny_names() {
	param "$1"
	rules="$rules(deny file-read* file-write* (prefix (string-append (param \"$key\") \"/$2\")))
"
}

deny_tree() {
	param "$1"
	rules="$rules(deny file-read* file-write* (subpath (param \"$key\")))
"
}

deny_socket() {
	param "$1"
	rules="$rules(deny network-outbound (remote unix-socket (path-literal (param \"$key\"))))
"
}

# The proof lists each WhatsApp folder that exists; every listing must fail.
proof_dirs=
proof_count=0

# guard_folders DIR PREFIX: deny PREFIX* in DIR, by its resolved path. An
# entry that is a symlink to a folder elsewhere is denied there too.
guard_folders() {
	dir=$1
	if resolve "$dir"; then
		dir=$resolved
	fi
	deny_names "$dir" "$2"
	for entry in "$dir/$2"*; do
		[ -e "$entry" ] || [ -L "$entry" ] || continue
		quote "$entry"
		proof_dirs="$proof_dirs $quoted"
		proof_count=$((proof_count + 1))
		if [ -L "$entry" ] && resolve "$entry"; then
			deny_tree "$resolved"
		fi
	done
}

case ${HOME:-} in
/*) ;;
*) fail 125 "HOME is not set to an absolute path; nothing was started" ;;
esac
resolve "$HOME" || fail 125 "cannot resolve HOME; nothing was started"
home=$resolved
guard_folders "$home/Library/Group Containers" group.net.whatsapp.
guard_folders "$home/Library/Containers" net.whatsapp.

# Private copies made by a whts running outside the guard.
uid=$(id -u)
case $uid in
'' | *[!0-9]*) fail 125 "cannot read the user id; nothing was started" ;;
esac
quote "UID=$uid"
params="$params -D $quoted"
rules="$rules(deny file-read* file-write* (regex (string-append \"/whts-snapshot-\" (param \"UID\") \"-\")))
"

# socket PATH: deny connecting to the socket, by its path as given and with
# its folder resolved.
socket() {
	case $1 in
	/*) ;;
	*) fail 125 "the terminal socket path is not absolute; nothing was started; see --allow-terminal-control" ;;
	esac
	deny_socket "$1"
	if resolve "${1%/*}/"; then
		resolved=$resolved/${1##*/}
		[ "$resolved" = "$1" ] || deny_socket "$resolved"
	fi
}

# unescape URL-PATH: set $unescaped to URL-PATH with %XX escapes decoded.
unescape() {
	rest=$1
	unescaped=
	while [ -n "$rest" ]; do
		case $rest in
		%00*) fail 125 "the Rex socket path is not usable; nothing was started; see --allow-terminal-control" ;;
		%[0-9A-Fa-f][0-9A-Fa-f]*)
			hex=${rest#%}
			hex=${hex%"${hex#??}"}
			# shellcheck disable=SC2059 # the format is a single octal escape
			byte=$(printf "\\$(printf '%03o' "0x$hex")"; echo .)
			unescaped=$unescaped${byte%.}
			rest=${rest#%??}
			;;
		*)
			unescaped=$unescaped${rest%"${rest#?}"}
			rest=${rest#?}
			;;
		esac
	done
}

if [ "$allow_terminal" = 0 ]; then
	# TMUX is "socket,pid,session"; the socket path may contain commas.
	if [ -n "${TMUX:-}" ]; then
		path=${TMUX%,*}
		socket "${path%,*}"
	fi
	if [ -n "${REX_SERVER:-}" ]; then
		case $REX_SERVER in
		unix://*) ;;
		*) fail 125 "REX_SERVER is not a unix socket; nothing was started; see --allow-terminal-control" ;;
		esac
		unescape "${REX_SERVER#unix://}"
		socket "$unescaped"
	fi
fi

# The write probe: a new folder with a whts snapshot name must be refused
# inside the sandbox. Check first that it could be made outside it.
tmp=${TMPDIR:-/tmp}
resolve "$tmp" || fail 125 "cannot resolve the temporary folder; nothing was started"
probe=$resolved/whts-snapshot-$uid-guard-probe.$$
if ! mkdir -m 700 -- "$probe" 2>/dev/null || ! rmdir -- "$probe" 2>/dev/null; then
	fail 125 "cannot use the temporary folder; nothing was started"
fi

profile="(version 1)
(allow default)
$rules"

# Runs inside the sandbox, in the process that becomes the command: no
# WhatsApp folder may be listed and the probe folder may not be made.
# shellcheck disable=SC2016 # expanded by the inner shell
proof='
n=$1
shift
ok=1
while [ "$n" -gt 0 ]; do
	if /bin/ls -a -- "$1" >/dev/null 2>&1; then ok=0; fi
	shift
	n=$((n - 1))
done
if /bin/mkdir -- "$1" 2>/dev/null; then
	/bin/rmdir -- "$1" 2>/dev/null
	ok=0
fi
shift
if [ "$ok" != 1 ]; then
	printf "%s\n" "whatsapp-guard: the sandbox did not block the WhatsApp folders; nothing was started" >&2
	exit 125
fi
exec "$@"
'

# sandbox-exec -p PROFILE -D ... -- /bin/sh -c PROOF NAME COUNT DIR... PROBE
# COMMAND ARGUMENT...: built from the end, so the command's own arguments
# are never re-split. $params and $proof_dirs hold quoted words only.
set -- "$probe" "$@"
eval "set -- $proof_dirs \"\$@\""
set -- -- /bin/sh -c "$proof" whatsapp-guard "$proof_count" "$@"
eval "set -- $params \"\$@\""
exec "$sandbox" -p "$profile" "$@"
