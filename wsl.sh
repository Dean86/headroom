# Runs inside a WSL distribution, as its normal user. Headroom sends this file
# followed by one call to main. Fields are separated by tabs. It asks for
# nothing outside the home folder and /tmp, and never follows links.
PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
export PATH LC_ALL=C
umask 077
TAB=$(printf '\t')
NL='
'
H=$(readlink -f "${HOME:-/nonexistent}")
T=${HEADROOM_TMP:-/tmp} # only the tests change this
ME=$(id -u)
OLD=4320 # three days, in minutes

say() { l=$1; shift; for x; do l="$l$TAB$x"; done; printf '%s\n' "$l"; }
plain() { case $1 in *"$TAB"*|*"$NL"*|*"$(printf '\r')"*) return 1;; esac; }

# Every path that a running program has open, runs from, or was started with.
note_use() {
  find /proc/[0-9]*/exe /proc/[0-9]*/cwd /proc/[0-9]*/fd -maxdepth 1 -type l -printf '%l\n'
  cat /proc/[0-9]*/maps | awk '$6 ~ /^\// { sub(/^([^ ]+ +)([^ ]+ +)([^ ]+ +)([^ ]+ +)([^ ]+ +)/, ""); if (!seen[$0]++) print }'
  for p in /proc/[0-9]*; do [ "$p" = "/proc/$$" ] || tr '\0' '\n' <"$p/cmdline"; done
  awk 'NF > 7 { print $8 }' /proc/net/unix
}
in_use() { grep -qF -- "$1/" "$USE" || grep -qxF -- "$1" "$USE"; }

# The last check before anything is measured or removed.
ok() {
  [ -e "$1" ] && [ ! -L "$1" ] && [ "$(readlink -f "$1")" = "$1" ] || return 1
  [ "$(stat -c %u "$1")" = "$ME" ] || return 1
  case $1 in
    "$H/.ssh"|"$H/.ssh/"*|"$H/.gnupg"|"$H/.gnupg/"*) return 1;;
    "$H"/?*|"$T"/?*) [ "$(stat -c %d "$1")" = "$(stat -c %d "$(dirname "$1")")" ];;
    *) return 1;;
  esac
}

# Fixed places. "each" judges every item in the folder by itself, "old" also
# wants everything in the item to be unchanged for three days.
RULES='npm npx yarn pip uv pnpm bun gobuild gomod gradle cargo playwright cypress electron nodegyp hardhat huggingface thumbs trash tmp claude'
rule() {
  mode=whole
  case $1 in
    npm) set -- "$H/.npm/_cacache";;
    npx) mode=each; set -- "$H/.npm/_npx";;
    yarn) set -- "$H/.cache/yarn" "$H/.yarn/berry/cache";;
    pip) set -- "$H/.cache/pip";;
    uv) set -- "$H/.cache/uv";;
    pnpm) set -- "$H/.cache/pnpm";;
    bun) set -- "$H/.bun/install/cache";;
    gobuild) set -- "$H/.cache/go-build";;
    gomod) set -- "$H/go/pkg/mod";;
    gradle) set -- "$H/.gradle/caches";;
    cargo) set -- "$H/.cargo/registry/cache" "$H/.cargo/registry/src";;
    playwright) set -- "$H/.cache/ms-playwright";;
    cypress) set -- "$H/.cache/Cypress";;
    electron) set -- "$H/.cache/electron" "$H/.cache/electron-builder";;
    nodegyp) set -- "$H/.cache/node-gyp";;
    hardhat) set -- "$H/.cache/hardhat-nodejs";;
    huggingface) set -- "$H/.cache/huggingface/hub";;
    thumbs) set -- "$H/.cache/thumbnails";;
    trash) set -- "$H/.local/share/Trash";;
    tmp) mode=old; set -- "$T";;
    claude) mode=old; set -- "$T/claude-$ME"/*;;
    *) return 1;;
  esac
  for d; do
    [ -d "$d" ] && [ ! -L "$d" ] || continue
    if [ $mode = whole ]; then ok "$d" && printf '%s\n' "$d"; continue; fi
    for i in "$d"/* "$d"/.[!.]*; do
      plain "$i" && ok "$i" || continue
      [ "$i" = "$T/claude-$ME" ] && continue
      if [ $mode = old ]; then
        n=$(find "$i" \( -mmin -$OLD -o -cmin -$OLD \) -print -quit 2>/dev/null) && [ -z "$n" ] || continue
      fi
      printf '%s\n' "$i"
    done
  done
}

kb() { du -xskc -- "$@" 2>/dev/null | tail -n 1 | cut -f 1; }

scan_rules() {
  for id in $RULES; do
    list=$(rule $id); [ -n "$list" ] || continue
    size=0; held=0; set --
    while IFS= read -r p; do if in_use "$p"; then held=$((held + 1)); else set -- "$@" "$p"; fi; done <<END
$list
END
    if [ $# -gt 0 ]; then size=$(kb "$@"); fi
    where=$(printf '%s\n' "$list" | head -n 1)
    case $id in npx|tmp|cargo) where=$(dirname "$where");; claude) where=$T/claude-$ME;; esac
    say rule $id "${size:-0}" $# $held "$where"
  done
}

# A folder counts as rebuildable only with its project file beside it.
kind() {
  p=$(dirname "$1")
  case ${1##*/} in
    node_modules) [ -f "$p/package.json" ] && echo node_modules;;
    .next) [ -f "$p/package.json" ] && echo 'Next.js build';;
    target) if [ -f "$p/Cargo.toml" ]; then echo 'Rust build'; elif [ -f "$p/pom.xml" ]; then echo 'Maven build'; fi;;
    venv|.venv) [ -f "$1/pyvenv.cfg" ] && { [ -f "$p/requirements.txt" ] || [ -f "$p/pyproject.toml" ]; } && echo 'Python environment';;
  esac
}
scan_projects() {
  find "$H" -xdev \( -path "$H/.*" -o -path "$H/go/pkg" -o -path "$H/snap" \) -prune -o -type d \( -name node_modules -o -name .next -o -name target -o -name venv -o -name .venv \) -prune -print 2>/dev/null |
  while IFS= read -r d; do
    k=$(kind "$d"); [ -n "$k" ] && plain "$d" && ok "$d" || continue
    s=$(kb "$d"); [ "${s:-0}" -ge 5120 ] || continue
    last=$(find "$(dirname "$d")" -xdev \( -name node_modules -o -name .next -o -name target -o -name venv -o -name .venv -o -name .git \) -prune -o -type f -printf '%T@\n' 2>/dev/null | awk '$1 > m { m = $1 } END { printf "%d", m }')
    held=0; in_use "$(dirname "$d")" && held=1
    say project "$s" "$last" $held "$k" "$d"
  done
}

scan_big() {
  find / -xdev -type f -size +100M -printf '%b\t%T@\t%p\n' 2>/dev/null | sort -rn | head -n 40 |
  while IFS=$TAB read -r b t p; do say file $((b / 2)) "${t%.*}" "$p"; done
}
scan_dirs() {
  du -xk --max-depth=3 "$H" 2>/dev/null | awk '$1 >= 307200' |
  while IFS=$TAB read -r s p; do say dir "$s" "$p"; done
}
disk() { df -Pk / | awk 'NR == 2 { print $3 }'; }

drop() { # path
  ok "$1" || return 1
  case $1 in "$H/go/pkg/mod") chmod -R u+w "$1" 2>/dev/null;; esac
  rm -rf --one-file-system -- "$1" 2>/dev/null
  [ ! -e "$1" ]
}

main() {
  case $H in ''|/|/mnt|/mnt/*|/nonexistent) say error 'The home folder could not be found'; return;; esac
  what=$1; shift
  USE=$(mktemp "$T/headroom-use.XXXXXX") || { say error 'Linux has no room for a small temporary file'; return; }
  trap 'rm -f "$USE"' EXIT; trap 'exit 1' HUP INT TERM
  note_use >"$USE" 2>/dev/null
  # Without this list nothing could be recognised as in use.
  [ -s "$USE" ] || { say error 'Running programs could not be checked'; return; }
  case $what in
    scan)
      say home "$H"; say used "$(disk)"
      scan_rules & scan_projects & scan_big & scan_dirs & wait;;
    clean) # each argument is a rule id or project:<folder>
      a=$(disk)
      for x; do
        say now "$x"; gone=0; left=0
        case $x in
          project:*)
            d=${x#project:}
            if [ -d "$d" ] && [ -n "$(kind "$d")" ] && ! in_use "$(dirname "$d")" && drop "$d"; then gone=1; else left=1; fi;;
          *)
            list=$(rule "$x")
            while IFS= read -r p; do
              [ -n "$p" ] || continue
              if in_use "$p"; then left=$((left + 1)); elif drop "$p"; then gone=$((gone + 1)); else left=$((left + 1)); fi
            done <<END
$list
END
            ;;
        esac
        sync -f "$H" 2>/dev/null
        b=$(disk); f=$((a - b)); [ $f -gt 0 ] || f=0; a=$b
        say cleaned "$x" $f $gone $left
      done
      say used "$(disk)";;
  esac
  say done
}
