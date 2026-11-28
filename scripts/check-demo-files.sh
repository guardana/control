#!/usr/bin/env bash
# shellcheck source-path=SCRIPTDIR
# Reads the files: of the archive whose id is demo in .goreleaser.yaml, without
# building anything, and fails unless every file of the demo the repository
# holds, Go sources aside, is matched by a src there, every src under the demo
# matches at least one such file, and the demo's call.sh is given mode 0755
# there and is executable in git (on disk in a tree with no .git). A src is
# matched as goreleaser globs it: one path component at a time, so neither `*`
# nor `?` crosses a `/`; every other glob character is refused, since bash and
# goreleaser read brackets, negation and extended patterns differently. scripts/check-demo-archive.sh proves the same of a built
# archive, which only a release snapshot makes; this check runs on every pull
# request.
#
# It reads the configuration in the one shape it knows (a block list of
# archives, each a mapping; a block list of files, each a src with an optional
# info whose mode is a plain value) and refuses anything else, naming the line,
# rather than pass over a configuration it did not read. A demo archive whose
# format is binary or none packs no files:, so that is refused too.
set -euo pipefail

_DEMO_FILES_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" >/dev/null 2>&1 && pwd)"
# shellcheck source=lib/repo-files.sh
. "${_DEMO_FILES_DIR}/lib/repo-files.sh"

die() {
  printf 'check-demo-files: %s\n' "$*" >&2
  exit 1
}

root="$(repo_root)"
cd "${root}"

config=.goreleaser.yaml
demo=examples/vulnerable-mcp-agent
call="${demo}/call.sh"

[[ -f "${config}" ]] || die "${config} is missing"
# goreleaser takes the first of its default names that exists.
for earlier in .config/goreleaser.yml .config/goreleaser.yaml .goreleaser.yml; do
  [[ ! -e "${earlier}" ]] || die "${earlier} exists, and goreleaser reads it before ${config}"
done

lines=()
while IFS= read -r line || [[ -n "${line}" ]]; do
  lines+=("${line}")
done <"${config}"
[[ ${#lines[@]} -gt 0 ]] || die "${config} is empty"

shape() {
  die "${config}:$(($1 + 1)): $2"
}

# skip <index>: true for a blank or comment line.
skip() {
  [[ "${lines[$1]}" =~ ^[[:space:]]*(#.*)?$ ]]
}

# measure <index>: sets ind to the line's leading spaces and text to the rest,
# and refuses a tab among them.
measure() {
  local l="${lines[$1]}"
  text="${l#"${l%%[! ]*}"}"
  ind=$((${#l} - ${#text}))
  [[ "${text}" != $'\t'* ]] || shape "$1" "a tab indents \"${l}\""
}

# keyval <index> <text>: splits one "key: value" into key and val, the value
# with a trailing comment removed.
key_re='^([A-Za-z_][A-Za-z0-9_]*):([[:space:]]+(.*))?$'
keyval() {
  [[ "$2" =~ ${key_re} ]] || shape "$1" "\"$2\" is not a key and a value"
  key="${BASH_REMATCH[1]}"
  val="${BASH_REMATCH[3]}"
  [[ "${val}" != \#* ]] || val=""
  val="${val%%[[:space:]]#*}"
  val="${val%"${val##*[! ]}"}"
}

# scalar <index> <value>: sets plain to the value without its quotes, refusing
# what is not one plain string.
scalar() {
  local v="$2"
  case "${v}" in
    \"*\") v="${v:1:${#v}-2}"; [[ "${v}" != *[\"\\]* ]] || shape "$1" "the value $2 holds an escape or a quote" ;;
    \'*\') v="${v:1:${#v}-2}"; [[ "${v}" != *\'* ]] || shape "$1" "the value $2 holds a quote" ;;
    [\"\'\&\*\!\|\>\{\[%@\`]*) shape "$1" "the value $2 is not a plain string" ;;
  esac
  [[ -n "${v}" ]] || shape "$1" "a value is empty"
  plain="${v}"
}

# The archives: block, cut into entries, each a start and an end line.
archives=-1
for ((i = 0; i < ${#lines[@]}; i++)); do
  skip "${i}" && continue
  measure "${i}"
  if [[ ${ind} -eq 0 && "${text}" == archives:* ]]; then
    [[ ${archives} -lt 0 ]] || shape "${i}" "a second archives:"
    keyval "${i}" "${text}"
    [[ -z "${val}" ]] || shape "${i}" "archives: holds \"${val}\" on its own line, not a block list"
    archives="${i}"
  fi
done
[[ ${archives} -ge 0 ]] || die "${config} has no archives:"

starts=()
ends=()
for ((i = archives + 1; i < ${#lines[@]}; i++)); do
  skip "${i}" && continue
  measure "${i}"
  if [[ ${ind} -eq 0 ]]; then
    [[ "${text}" != -* ]] || shape "${i}" "archives: holds \"${text}\", which is not an entry of a block list at two spaces"
    break
  fi
  if [[ ${ind} -eq 2 && "${text}" == "- "[!\ ]* ]]; then
    [[ ${#starts[@]} -eq 0 ]] || ends+=("${i}")
    starts+=("${i}")
  elif [[ ${ind} -lt 4 || ${#starts[@]} -eq 0 ]]; then
    shape "${i}" "archives: holds \"${text}\", which is not an entry of a block list at two spaces"
  fi
done
ends+=("${i}")

# A line of an entry, with the entry's first line read without its dash.
entry_line() {
  measure "$1"
  if [[ "$1" -eq "$2" ]]; then
    text="${text#- }"
    ind=4
  fi
}

found=""
demo_start=-1
demo_end=-1
for ((e = 0; e < ${#starts[@]}; e++)); do
  id=""
  for ((i = starts[e]; i < ends[e]; i++)); do
    skip "${i}" && continue
    entry_line "${i}" "${starts[e]}"
    [[ ${ind} -eq 4 ]] || continue
    [[ "${text}" != -* ]] || shape "${i}" "an archive holds \"${text}\", a list at its own keys' indentation"
    keyval "${i}" "${text}"
    [[ "${key}" == id ]] || continue
    [[ -z "${id}" ]] || shape "${i}" "an archive has a second id"
    scalar "${i}" "${val}"
    id="${plain}"
  done
  found+=" ${id:-(none)}"
  if [[ "${id}" == demo ]]; then
    [[ ${demo_start} -lt 0 ]] || shape "${starts[e]}" "a second archive has id demo"
    demo_start="${starts[e]}"
    demo_end="${ends[e]}"
  fi
done
[[ ${demo_start} -ge 0 ]] || die "${config} has no archive with id demo; found archive id(s):${found:- none}"

# The demo archive's files:, one src and its mode (empty when none is given)
# per entry.
srcs=()
modes=()
src_at=()
files_at=-1
in_files=0
item=-1
in_info=0
in_format=0
# Only * and ? mean the same to bash and to goreleaser's glob.
refused_glob="[](){}|@+!^\\"
no_archive_re='(^|[^A-Za-z0-9_.-])(binary|none)([^A-Za-z0-9_.-]|$)'
mode_re='[{,][[:space:]]*mode:[[:space:]]*([^,}[:space:]]+)[[:space:]]*[,}]'
for ((i = demo_start; i < demo_end; i++)); do
  skip "${i}" && continue
  entry_line "${i}" "${demo_start}"
  if [[ ${ind} -eq 4 ]]; then
    [[ "${text}" != -* ]] || shape "${i}" "the demo archive holds \"${text}\", a list at its own keys' indentation"
    keyval "${i}" "${text}"
    in_files=0
    in_format=0
    case "${key}" in format | formats | format_overrides) in_format=1 ;; esac
  fi
  if [[ ${in_format} -eq 1 && "${text}" =~ ${no_archive_re} ]]; then
    shape "${i}" "the demo archive's format is ${BASH_REMATCH[2]} (\"${text}\"), which packs no files:"
  fi
  if [[ ${ind} -eq 4 ]]; then
    [[ "${key}" == files ]] || continue
    [[ ${files_at} -lt 0 ]] || shape "${i}" "the demo archive has a second files:"
    [[ -z "${val}" ]] || shape "${i}" "the demo archive's files: holds \"${val}\" on its own line, not a block list"
    files_at="${i}"
    in_files=1
    continue
  fi
  [[ ${in_files} -eq 1 ]] || continue
  if [[ ${ind} -eq 6 ]]; then
    [[ "${text}" == "- "[!\ ]* && "${text#- }" =~ ${key_re} ]] ||
      shape "${i}" "the demo archive's files: holds \"${text}\", a shape this check does not read"
    [[ ${item} -lt 0 || -n "${srcs[item]}" ]] || shape "${src_at[item]}" "an entry of the demo archive's files: has no src"
    item=$((item + 1))
    srcs[item]=""
    modes[item]=""
    src_at[item]="${i}"
    in_info=0
    text="${text#- }"
    ind=8
  fi
  if [[ ${ind} -eq 8 ]]; then
    [[ ${item} -ge 0 ]] || shape "${i}" "the demo archive's files: holds \"${text}\", a shape this check does not read"
    keyval "${i}" "${text}"
    in_info=0
    case "${key}" in
      src)
        [[ -z "${srcs[item]}" ]] || shape "${i}" "an entry of the demo archive's files: has a second src"
        scalar "${i}" "${val}"
        [[ "${plain}" != /* && "${plain}" != *'**'* ]] ||
          shape "${i}" "src ${plain} uses a pattern this check does not read"
        for ((c = 0; c < ${#refused_glob}; c++)); do
          [[ "${plain}" != *"${refused_glob:c:1}"* ]] ||
            shape "${i}" "src ${plain} holds ${refused_glob:c:1}, which this check does not read as goreleaser does"
        done
        srcs[item]="${plain}"
        ;;
      info)
        if [[ -z "${val}" ]]; then
          in_info=1
        elif [[ "${val}" == \{*\} ]]; then
          if [[ "${val}" =~ ${mode_re} ]]; then
            modes[item]="${BASH_REMATCH[1]}"
            [[ "${val#*mode:}" != *mode:* ]] || shape "${i}" "an info holds a second mode"
          fi
        else
          shape "${i}" "an info holds \"${val}\", neither a block nor a one-line mapping"
        fi
        ;;
      *) shape "${i}" "an entry of the demo archive's files: holds ${key}:, which this check does not read" ;;
    esac
  elif [[ ${ind} -eq 10 && ${in_info} -eq 1 ]]; then
    keyval "${i}" "${text}"
    case "${key}" in
      mode) modes[item]="${val}" ;;
      owner | group | mtime) ;;
      *) shape "${i}" "an info holds ${key}:, which this check does not read" ;;
    esac
  else
    shape "${i}" "the demo archive's files: holds \"${text}\", a shape this check does not read"
  fi
done
[[ ${files_at} -ge 0 ]] || die "the archive with id demo in ${config} has no files:"
[[ ${item} -ge 0 ]] || die "the demo archive's files: in ${config} lists no src"
[[ ${item} -lt 0 || -n "${srcs[item]}" ]] || shape "${src_at[item]}" "an entry of the demo archive's files: has no src"

# matches <pattern> <path>: goreleaser's glob, one component at a time.
matches() {
  local p="$1" f="$2"
  while :; do
    # Unquoted on purpose: the component is a glob.
    # shellcheck disable=SC2053
    [[ "${f%%/*}" == ${p%%/*} ]] || return 1
    if [[ "${p}" != */* || "${f}" != */* ]]; then
      [[ "${p}" != */* && "${f}" != */* ]]
      return
    fi
    p="${p#*/}"
    f="${f#*/}"
  done
}

listed="$(repo_files "${demo}/*")" || die "repo_files could not list ${demo}"
files=()
while IFS= read -r rel; do
  [[ -n "${rel}" && "${rel}" != *.go ]] || continue
  files+=("${rel}")
done <<<"${listed}"
[[ ${#files[@]} -gt 0 ]] || die "found no file of ${demo} to look for; the listing stopped working"

problems=0
fail() {
  printf 'FAIL %s\n' "$*" >&2
  problems=$((problems + 1))
}

under=0
for ((s = 0; s <= item; s++)); do
  src="${srcs[s]}"
  [[ "${src}" == "${demo}/"* ]] || continue
  under=$((under + 1))
  [[ ! -d "${src}" ]] || shape "${src_at[s]}" "src ${src} names a directory; this check reads file patterns"
  hit=0
  for rel in "${files[@]}"; do
    matches "${src}" "${rel}" && { hit=1; break; }
  done
  [[ ${hit} -eq 1 ]] || fail "src ${src} of the demo archive matches no file of ${demo} (Go sources aside)"
done

has_call=0
for rel in "${files[@]}"; do
  hit=0
  [[ "${rel}" != "${call}" ]] || has_call=1
  for ((s = 0; s <= item; s++)); do
    matches "${srcs[s]}" "${rel}" || continue
    hit=1
    if [[ "${rel}" == "${call}" ]]; then
      case "${modes[s]}" in
        0755 | 0o755) ;;
        "") fail "src ${srcs[s]} gives ${call} no mode, and it needs 0755" ;;
        *) fail "src ${srcs[s]} gives ${call} mode ${modes[s]}, not 0755" ;;
      esac
    fi
  done
  [[ ${hit} -eq 1 ]] || fail "${rel} is in the repository and no src of the demo archive matches it"
done

if [[ ${has_call} -eq 0 ]]; then
  fail "${call} is not in the repository"
  where="(none to check)"
elif repo_is_work_tree; then
  where="executable in git"
  staged="$(git -C "${root}" ls-files -s -- "${call}")" || die "git could not list ${call}"
  if [[ -z "${staged}" ]]; then
    fail "${call} is not in git's index"
  elif [[ "${staged%% *}" != 100755 ]]; then
    fail "${call} is mode ${staged%% *} in git, not 100755"
  fi
else
  where="executable on disk, no .git"
  [[ -x "${call}" ]] || fail "${call} is not executable"
fi

[[ ${problems} -eq 0 ]] || die "${problems} problem(s) between ${config}'s demo archive and ${demo}"
printf 'check-demo-files: %d file(s) of %s (Go sources aside) each matched by one of %d src line(s) of the demo archive, %d under the demo each matching a file; call.sh 0755 there and %s\n' \
  "${#files[@]}" "${demo}" "$((item + 1))" "${under}" "${where}"
