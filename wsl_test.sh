#!/bin/sh
# Tests wsl.sh against a made-up home folder. Run it inside Linux: sh wsl_test.sh
cd "$(dirname "$0")" || exit 1
W=$(mktemp -d); W=$(readlink -f "$W"); export HOME="$W/home" HEADROOM_TMP="$W/tmp"
trap 'kill $BUSY 2>/dev/null; rm -rf "$W"' EXIT
bad=0; check() { if eval "$2"; then echo "ok   $1"; else echo "FAIL $1"; bad=1; fi; }
run() { { cat wsl.sh; echo "main $1 </dev/null"; } | sh -s; }
fill() { mkdir -p "$(dirname "$1")"; head -c "${2:-20000}" /dev/zero >"$1"; }
U=$(id -u); old='touch -d 2020-01-01'

mkdir -p "$HOME" "$HEADROOM_TMP"
fill "$W/precious/photo"; fill "$HOME/keep/notes"
fill "$HOME/.npm/_cacache/a"; ln -s "$W/precious" "$HOME/.npm/_cacache/link"
mkdir -p "$HOME/.cache"; ln -s "$W/precious" "$HOME/.cache/yarn"            # a moved cache
fill "$HOME/.npm/_npx/idle/x"; fill "$HOME/.npm/_npx/live/x"
fill "$HOME/.cache/uv/x"; fill "$HOME/.cache/pip/x"
fill "$HOME/go/pkg/mod/m/x"; chmod -R a-w "$HOME/go/pkg/mod"
fill "$HOME/it's a \$(touch $W/pwned) app/node_modules/big" 7000000; echo '{}' >"$HOME/it's a \$(touch $W/pwned) app/package.json"
A="$HOME/it's a \$(touch $W/pwned) app"
fill "$HOME/plain/target/big" 7000000; fill "$HOME/plain/target.txt"          # no manifest
fill "$HOME/served/node_modules/big" 7000000; echo '{}' >"$HOME/served/package.json"
fill "$HEADROOM_TMP/new"; fill "$HEADROOM_TMP/copied"; $old "$HEADROOM_TMP/copied" # old date, made now
fill "$HEADROOM_TMP/claude-$U/proj/session/x"
( cd "$HOME/served" && exec sleep 300 ) & BUSY=$!
sleep 300 3<"$HOME/.npm/_npx/live/x" & BUSY="$BUSY $!"
sleep 300 3<"$HOME/.cache/uv/x" & BUSY="$BUSY $!"
sleep 1

run scan >"$W/scan"
check 'scan finishes'               'grep -qx done "$W/scan"'
check 'scan removes nothing'        '[ -e "$HOME/.npm/_cacache/a" ] && [ -e "$HOME/.cache/pip/x" ] && [ -e "$A/node_modules/big" ]'
check 'moved cache is not offered'  '! grep -q "^rule	yarn" "$W/scan"'
check 'one npx tool held back'      'grep -q "^rule	npx	[0-9]*	1	1	" "$W/scan"'
check 'uv held back as a whole'     'grep -q "^rule	uv	0	0	1	" "$W/scan"'
check 'recent temp not offered'     '! grep -q "^rule	tmp" "$W/scan" && ! grep -q "^rule	claude" "$W/scan"'
check 'target needs a manifest'     '! grep -q "plain/target" "$W/scan"'
check 'odd project name is found'   'grep -qF "$A/node_modules" "$W/scan"'
check 'project in use is marked'    'grep "served/node_modules" "$W/scan" | grep -q "^project	[0-9]*	[0-9]*	1	"'
check 'no temporary file left'      '! ls "$HEADROOM_TMP" | grep -q headroom-use'

q() { printf "'%s'" "$(printf %s "$1" | sed "s/'/'\\\\''/g")"; }
run "clean npm npx yarn uv gomod tmp claude nonsense ../keep $(q "project:$A/node_modules") $(q "project:$HOME/served/node_modules") $(q "project:$HOME/plain/target") $(q "project:$HOME/keep") $(q "project:$W/precious") $(q "project:$HOME")" >"$W/clean"
check 'clean finishes'              'grep -qx done "$W/clean"'
check 'cache is gone'               '[ ! -e "$HOME/.npm/_cacache" ]'
check 'read-only Go cache is gone'  '[ ! -e "$HOME/go/pkg/mod" ]'
check 'links are not followed'      '[ -e "$W/precious/photo" ]'
check 'unselected cache stays'      '[ -e "$HOME/.cache/pip/x" ]'
check 'idle npx tool goes'          '[ ! -e "$HOME/.npm/_npx/idle" ]'
check 'running npx tool stays'      '[ -e "$HOME/.npm/_npx/live/x" ] && [ -e "$HOME/.cache/uv/x" ]'
check 'recent temp stays'           '[ -e "$HEADROOM_TMP/new" ] && [ -e "$HEADROOM_TMP/copied" ] && [ -e "$HEADROOM_TMP/claude-$U/proj/session/x" ]'
check 'packages go, code stays'     '[ ! -e "$A/node_modules" ] && [ -e "$A/package.json" ]'
check 'names cannot run commands'   '[ ! -e "$W/pwned" ]'
check 'project in use stays'        '[ -e "$HOME/served/node_modules/big" ]'
check 'unproven folders stay'       '[ -e "$HOME/plain/target/big" ] && [ -e "$HOME/keep/notes" ]'
check 'what stayed is reported'     'grep "served/node_modules" "$W/clean" | grep -q "^cleaned	.*	0	1$"'

# Age is judged by change time too, which touch cannot fake, so shorten the wait instead.
sed 's/^OLD=.*/OLD=0/' wsl.sh >"$W/now.sh"
{ cat "$W/now.sh"; echo 'main clean tmp claude </dev/null'; } | sh -s >"$W/c2"
check 'old temp goes when old'      '[ ! -e "$HEADROOM_TMP/new" ] && [ ! -e "$HEADROOM_TMP/claude-$U/proj/session" ]'
HOME=/ ; run scan >"$W/scan3"; check 'refuses / as home' 'grep -q "^error" "$W/scan3"'
exit $bad
