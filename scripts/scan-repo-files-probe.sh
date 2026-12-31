#!/usr/bin/env bash
# shellcheck source-path=SCRIPTDIR
# The negative control of scripts/scan-repo-files.sh. It stages the script,
# its gitleaks.toml and scripts/lib/repo-files.sh in a tree with no .git, where
# the scan reads every file, and for the cases that depend on how files are
# listed and copied in a git work tree as well, which is where the required
# check runs. Each case must pass or fail as named and say why:
#   pass     a tree holding one go.mod, both real scanners run, the go.mod
#            named as read; four lockfiles of the three kinds, nested ones
#            among them, each named by a stand-in scanner; a lockfile under
#            examples/ named as not read by the gate and by the product scope,
#            whose scanner is handed no examples/, and as read by the examples
#            scope; each of the two --advisories scopes with no gitleaks; a
#            symbolic link under examples/; a go.work git ignores
#   refused  a planted secret, which the real gitleaks finds; a lockfile the
#            real osv-scanner read whose "Scanned" line a stand-in drops or
#            renames; each of the four lockfiles left unread in turn; a tree
#            with no lockfile; a scanner that fails; a .gitleaksignore;
#            gitleaks or osv-scanner missing from PATH; a secret under
#            examples/; a scope with no lockfile of its own, a scan that read
#            outside its scope, and an argument the script does not know; a
#            go.work; a symbolic link outside examples/
# The real scanners need gitleaks and osv-scanner on PATH, and osv-scanner
# asks the advisory database over the network, as `make security` does.
set -euo pipefail

_PROBE_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" >/dev/null 2>&1 && pwd)"
# shellcheck source=lib/repo-files.sh
. "${_PROBE_DIR}/lib/repo-files.sh"

die() {
  printf 'scan-repo-files-probe: %s\n' "$*" >&2
  exit 1
}

root="$(repo_root)"
script="${root}/scripts/scan-repo-files.sh"
for file in "${script}" "${root}/scripts/gitleaks.toml" "${root}/scripts/lib/repo-files.sh"; do
  [[ -f "${file}" ]] || die "${file} is missing"
done
for tool in gitleaks osv-scanner; do
  command -v "${tool}" >/dev/null 2>&1 || die "${tool} is not on PATH, so the probe cannot run; make bootstrap installs it"
done
command -v git >/dev/null 2>&1 || die "git is not on PATH, so the probe cannot make a work tree"
real_gitleaks="$(command -v gitleaks)"
real_osv="$(command -v osv-scanner)"
# The go line of the root module, whose standard library the real scan of
# this repository already reads.
goline="$(grep -m 1 '^go [0-9]' "${root}/go.mod")" || die "no go directive in ${root}/go.mod"

tmp="$(mktemp -d)"
trap 'rm -rf "${tmp}"' EXIT
tree="${tmp}/tree"
mkdir -p "${tmp}/standin" "${tmp}/only-gitleaks" "${tmp}/only-osv" "${tmp}/badsed"
ln -s "${real_gitleaks}" "${tmp}/only-gitleaks/gitleaks"
ln -s "${real_osv}" "${tmp}/only-osv/osv-scanner"

# A sed that fails on the zero-package extraction alone, so the names of the
# files the scanner read as empty are lost.
printf '#!/usr/bin/env bash\ncase "$*" in *"found 0 package"*) exit 1 ;; esac\nexec %q "$@"\n' \
  "$(command -v sed)" >"${tmp}/badsed/sed"
chmod +x "${tmp}/badsed/sed"

# The stand-in scanner: STUB_OSV=drop or rename runs the real one and drops or
# renames the "Scanned" line of STUB_FILE; list prints one "Scanned" line for
# each of STUB_SCANNED, of no package for those also in STUB_EMPTY, and reads
# nothing; fail exits 1. Whatever the mode, a directory holding STUB_ABSENT is
# refused.
cat >"${tmp}/standin/osv-scanner" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
dir="${!#}"
if [[ -n "${STUB_ABSENT:-}" && -e "${dir}/${STUB_ABSENT}" ]]; then
  echo "stand-in osv-scanner: it was handed ${STUB_ABSENT}" >&2
  exit 1
fi
case "${STUB_OSV}" in
  drop) "${REAL_OSV}" "$@" | grep -vF -- "/${STUB_FILE} file" ;;
  rename) "${REAL_OSV}" "$@" | sed "s|/${STUB_FILE} file|/elsewhere/${STUB_FILE} file|" ;;
  list)
    printf 'Scanning dir %s\n' "${dir}"
    for f in ${STUB_SCANNED}; do
      found="1 package"
      [[ " ${STUB_EMPTY:-} " != *" ${f} "* ]] || found="0 packages"
      printf 'Scanned %s/%s file and found %s\n' "${dir}" "${f}" "${found}"
    done
    printf 'No issues found\n'
    ;;
  fail) echo "stand-in osv-scanner: the advisory database could not be reached" >&2; exit 1 ;;
  *) exit 64 ;;
esac
EOF
chmod 0755 "${tmp}/standin/osv-scanner"

# stage: a fresh tree holding the scan and nothing else.
stage() {
  rm -rf "${tree}"
  mkdir -p "${tree}/scripts/lib"
  cp "${script}" "${root}/scripts/gitleaks.toml" "${tree}/scripts/"
  cp "${root}/scripts/lib/repo-files.sh" "${tree}/scripts/lib/"
}

# clean_git runs a command with no git setting of this machine or of a caller
# that is itself a git hook, and keeps git from finding a repository above the
# scratch tree.
clean_git=(env -u GIT_DIR -u GIT_WORK_TREE -u GIT_INDEX_FILE -u GIT_COMMON_DIR -u GIT_OBJECT_DIRECTORY
  GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null GIT_CEILING_DIRECTORIES="${tmp}")

# stage_in export|work-tree: a fresh tree, in the second case a git work tree
# whose files are untracked. git reads a user's ignore file even with no global
# configuration, so the repository names an empty one.
stage_in() {
  stage
  [[ "$1" == work-tree ]] || return 0
  "${clean_git[@]}" git -c init.defaultBranch=main init -q --template= "${tree}"
  "${clean_git[@]}" git -C "${tree}" config core.excludesFile /dev/null
}

# plant <path in the tree>, the content on stdin.
plant() {
  mkdir -p "$(dirname "${tree}/$1")"
  cat >"${tree}/$1"
}

gomod() {
  printf 'module example.com/probe\n\n%s\n' "${goline}" | plant "$1"
}

# scan_args is what check hands the scan, nothing for the gate's own run. An
# empty array is unbound to bash 3.2 under set -u, hence the expansion there.
scan_args=()

cases=0
out=""
# check <name> <pass|fail> <text the output must hold> [VAR=value...]
# Runs the staged scan with the variables given.
check() {
  local name="$1" want="$2" text="$3" rc=0
  shift 3
  out="$("${clean_git[@]}" REAL_OSV="${real_osv}" "$@" \
    "${BASH}" "${tree}/scripts/scan-repo-files.sh" ${scan_args[@]+"${scan_args[@]}"} 2>&1)" || rc=$?
  if [[ "${want}" == pass && ${rc} -ne 0 ]]; then
    die "${name}: refused (exit ${rc}), want a pass:"$'\n'"${out}"
  fi
  if [[ "${want}" == fail && ${rc} -eq 0 ]]; then
    die "${name}: passed, want a refusal:"$'\n'"${out}"
  fi
  holds "${name}" "${text}"
  cases=$((cases + 1))
}

# holds <name> <text>: the last run's output holds the text.
holds() {
  [[ "${out}" == *"$2"* ]] || die "$1: the output does not say \"$2\":"$'\n'"${out}"
}

standin="PATH=${tmp}/standin:${PATH}"

stage
gomod go.mod
check "a clean tree" pass "osv-scanner read each of the 1 lockfile(s) repo_files lists outside examples/: go.mod; it lists no go.mod, uv.lock or package-lock.json under examples/"
holds "a clean tree" "staged from every file of this tree, which has no .git"
holds "a clean tree" "no leaks found"

# Split, so that no tracked file holds the token the scan must find.
printf 'deploy with %s%s%s\n' AK IA QYLPMN5HXKRZ4VWB | plant notes/deploy.txt
check "a planted secret" fail "leaks found: 1"
rm "${tree}/notes/deploy.txt"

check "a go.mod whose line is dropped" fail "osv-scanner printed no 'Scanned' line for go.mod" \
  "${standin}" STUB_OSV=drop STUB_FILE=go.mod
check "a go.mod whose line names another file" fail "osv-scanner printed no 'Scanned' line for go.mod" \
  "${standin}" STUB_OSV=rename STUB_FILE=go.mod
check "a scanner that fails" fail "osv-scanner exited 1" "${standin}" STUB_OSV=fail

printf '' | plant .gitleaksignore
check "an ignore list in the tree" fail "the repository holds .gitleaksignore"
rm "${tree}/.gitleaksignore"

lockfiles="go.mod nested/go.mod py/uv.lock web/package-lock.json"
gomod nested/go.mod
printf 'version = 1\n' | plant py/uv.lock
printf '{"lockfileVersion": 3}\n' | plant web/package-lock.json
check "four lockfiles, each read" pass \
  "osv-scanner read each of the 4 lockfile(s) repo_files lists outside examples/: go.mod nested/go.mod py/uv.lock web/package-lock.json" \
  "${standin}" STUB_OSV=list "STUB_SCANNED=${lockfiles}"
for unread in ${lockfiles}; do
  scanned=""
  for f in ${lockfiles}; do
    [[ "${f}" == "${unread}" ]] || scanned+="${f} "
  done
  check "${unread} left unread" fail "osv-scanner printed no 'Scanned' line for ${unread}," \
    "${standin}" STUB_OSV=list "STUB_SCANNED=${scanned}"
done

check "a lockfile read as holding no package" fail "osv-scanner found no package in py/uv.lock" \
  "${standin}" STUB_OSV=list "STUB_SCANNED=${lockfiles}" STUB_EMPTY=py/uv.lock
check "two empty lockfiles named in sorted order" fail "osv-scanner found no package in py/uv.lock web/package-lock.json," \
  "${standin}" STUB_OSV=list "STUB_SCANNED=web/package-lock.json py/uv.lock nested/go.mod go.mod" \
  "STUB_EMPTY=web/package-lock.json py/uv.lock"
check "a zero-package line whose name cannot be read" fail "osv-scanner found no package in" \
  "PATH=${tmp}/badsed:${tmp}/standin:${PATH}" STUB_OSV=list "STUB_SCANNED=${lockfiles}" STUB_EMPTY=py/uv.lock
check "a lockfile the real scanner reads as empty" fail "osv-scanner found no package in py/uv.lock web/package-lock.json,"

stage
printf 'readme\n' | plant README.md
check "a tree with no lockfile" fail "repo_files lists no go.mod, uv.lock or package-lock.json"

stage
gomod go.mod
for missing in gitleaks osv-scanner; do
  PATH=/usr/bin:/bin command -v "${missing}" >/dev/null 2>&1 &&
    die "${missing} is in /usr/bin or /bin, so the probe cannot take it off PATH"
done
check "no gitleaks" fail "gitleaks is not on PATH" "PATH=${tmp}/only-osv:/usr/bin:/bin"
check "no osv-scanner" fail "osv-scanner is not on PATH" "PATH=${tmp}/only-gitleaks:/usr/bin:/bin"

# One lockfile on each side of examples/, and every scope over that tree.
example=examples/x/package-lock.json
no_gitleaks="PATH=${tmp}/standin:/usr/bin:/bin"
outside_only="osv-scanner read each of the 1 lockfile(s) repo_files lists outside examples/: go.mod; not read: ${example}, "
printf '{"lockfileVersion": 3}\n' | plant "${example}"
check "the gate leaves examples/ out" pass "${outside_only}" \
  "${standin}" STUB_OSV=list STUB_SCANNED=go.mod STUB_ABSENT=examples
holds "the gate leaves examples/ out" "no leaks found"
check "the gate's scanner read examples/" fail "osv-scanner read ${example}, which is outside this scan's scope" \
  "${standin}" STUB_OSV=list "STUB_SCANNED=go.mod ${example}"

scan_args=(--advisories product)
check "the product scope, with no gitleaks" pass "${outside_only}" \
  "${no_gitleaks}" STUB_OSV=list STUB_SCANNED=go.mod STUB_ABSENT=examples
check "the product scope, with no osv-scanner" fail "osv-scanner is not on PATH" "PATH=${tmp}/only-gitleaks:/usr/bin:/bin"

# The stand-in names each file from the directory it is handed, which has to
# be examples/ for these names to match.
scan_args=(--advisories examples)
check "the examples scope, with no gitleaks" pass \
  "osv-scanner read each of the 1 lockfile(s) repo_files lists under examples/: ${example}" \
  "${no_gitleaks}" STUB_OSV=list STUB_SCANNED=x/package-lock.json
check "an example's lockfile left unread" fail "osv-scanner printed no 'Scanned' line for ${example}," \
  "${standin}" STUB_OSV=list STUB_SCANNED=
check "an example's lockfile read as holding no package" fail "osv-scanner found no package in ${example}," \
  "${standin}" STUB_OSV=list STUB_SCANNED=x/package-lock.json STUB_EMPTY=x/package-lock.json
check "an examples scan that fails" fail "osv-scanner exited 1" "${standin}" STUB_OSV=fail
check "the examples scope, with no osv-scanner" fail "osv-scanner is not on PATH" "PATH=${tmp}/only-gitleaks:/usr/bin:/bin"

scan_args=()
printf 'deploy with %s%s%s\n' AK IA QYLPMN5HXKRZ4VWB | plant examples/x/deploy.txt
check "a planted secret under examples/" fail "leaks found: 1" "${standin}" STUB_OSV=list STUB_SCANNED=go.mod

# The real scanner, handed a tree with a go.mod on each side.
stage
gomod go.mod
gomod examples/x/go.mod
check "the gate, by the real scanner" pass "outside examples/: go.mod; not read: examples/x/go.mod, "
scan_args=(--advisories examples)
check "the examples scope, by the real scanner" pass "under examples/: examples/x/go.mod" "PATH=${tmp}/only-osv:/usr/bin:/bin"

# Only the directory at the root is left out, not every one of that name.
stage
gomod web/examples/go.mod
gomod examples-of-use/go.mod
scan_args=()
check "other directories named like examples/" pass "outside examples/: examples-of-use/go.mod web/examples/go.mod; it lists no go.mod, uv.lock or package-lock.json under examples/" \
  "${standin}" STUB_OSV=list "STUB_SCANNED=web/examples/go.mod examples-of-use/go.mod"
scan_args=(--advisories examples)
check "no lockfile under examples/" fail "repo_files lists no go.mod, uv.lock or package-lock.json under examples/" \
  "${standin}" STUB_OSV=list STUB_SCANNED=

stage
gomod examples/x/go.mod
for scope in "" product; do
  scan_args=(${scope:+--advisories "${scope}"})
  check "lockfiles under examples/ alone, scope ${scope:-of the gate}" fail \
    "repo_files lists no go.mod, uv.lock or package-lock.json outside examples/" \
    "${standin}" STUB_OSV=list STUB_SCANNED=
done

stage
gomod go.mod
gomod examples/x/go.mod
usage="usage: scripts/scan-repo-files.sh [--advisories product|examples]"
readable=("${standin}" STUB_OSV=list "STUB_SCANNED=go.mod")
scan_args=(--everything)
check "an unknown argument" fail "${usage}" "${readable[@]}"
scan_args=("")
check "an empty argument" fail "${usage}" "${readable[@]}"
scan_args=(--advisories)
check "--advisories with no value" fail "${usage}" "${readable[@]}"
scan_args=(--advisories everything)
check "--advisories with an unknown value" fail "${usage}" "${readable[@]}"
scan_args=(--advisories product examples)
check "--advisories with two values" fail "${usage}" "${readable[@]}"

# How a work tree lists its files.
stage_in work-tree
gomod go.mod
scan_args=()
check "a clean work tree" pass "outside examples/: go.mod; it lists no go.mod, uv.lock or package-lock.json under examples/"
holds "a clean work tree" "staged from repo_files"
holds "a clean work tree" "no leaks found"
printf '{"lockfileVersion": 3}\n' | plant "${example}"
check "a work tree: the gate leaves examples/ out" pass "${outside_only}" \
  "${standin}" STUB_OSV=list STUB_SCANNED=go.mod STUB_ABSENT=examples
check "a work tree: a lockfile left unread" fail "osv-scanner printed no 'Scanned' line for go.mod," \
  "${standin}" STUB_OSV=list STUB_SCANNED=
check "a work tree: the gate's scanner read examples/" fail "osv-scanner read ${example}, which is outside this scan's scope" \
  "${standin}" STUB_OSV=list "STUB_SCANNED=go.mod ${example}"
scan_args=(--advisories product)
check "a work tree: the product scope" pass "${outside_only}" \
  "${no_gitleaks}" STUB_OSV=list STUB_SCANNED=go.mod STUB_ABSENT=examples
scan_args=(--advisories examples)
check "a work tree: the examples scope" pass "lists under examples/: ${example}" \
  "${no_gitleaks}" STUB_OSV=list STUB_SCANNED=x/package-lock.json

# A developer's own go.work is ignored and no build of the repository reads it;
# one added past the ignore rule is the repository's.
printf 'go.work\n' | plant .gitignore
printf '%s\n\nuse .\n' "${goline}" | plant go.work
scan_args=(--advisories product)
check "a work tree: a go.work git ignores" pass "${outside_only}" "${no_gitleaks}" STUB_OSV=list STUB_SCANNED=go.mod
"${clean_git[@]}" git -C "${tree}" add -f go.work
check "a work tree: a go.work added past the ignore rule" fail "the repository holds go.work:" \
  "${no_gitleaks}" STUB_OSV=list STUB_SCANNED=go.mod

# What would let a build of the product take a pin from a file the gate leaves
# out.
for tree_kind in export work-tree; do
  for scope in "" product examples; do
    scan_args=(${scope:+--advisories "${scope}"})
    scanned=go.mod
    [[ "${scope}" != examples ]] || scanned=x/go.mod
    readable=("${standin}" STUB_OSV=list "STUB_SCANNED=${scanned}")
    at="${tree_kind}, scope ${scope:-of the gate}"
    for work in go.work nested/go.work; do
      stage_in "${tree_kind}"
      gomod go.mod
      gomod examples/x/go.mod
      printf '%s\n\nuse ( . ./examples/x )\n' "${goline}" | plant "${work}"
      check "${work} in the tree, ${at}" fail "the repository holds ${work}:" "${readable[@]}"
    done
    [[ "${scope}" != examples ]] || continue

    stage_in "${tree_kind}"
    gomod go.mod
    gomod examples/x/go.mod
    printf 'version = 1\n' | plant examples/clients/uv.lock
    ln -s examples/clients "${tree}/clients"
    check "a linked directory outside examples/, ${at}" fail "the repository holds the symbolic link(s) clients outside examples/:" "${readable[@]}"
    rm "${tree}/clients"
    mkdir "${tree}/web"
    ln -s ../examples/clients/uv.lock "${tree}/web/pins"
    check "a linked file outside examples/, ${at}" fail "the repository holds the symbolic link(s) web/pins outside examples/:" "${readable[@]}"
    rm "${tree}/web/pins"
    ln -s ../../go.mod "${tree}/examples/x/root"
    check "a link under examples/, ${at}" pass "outside examples/: go.mod; not read: examples/clients/uv.lock examples/x/go.mod, " "${readable[@]}"

    stage_in "${tree_kind}"
    gomod go.mod
    gomod shown/x/go.mod
    ln -s shown "${tree}/examples"
    check "examples/ itself a link, ${at}" fail "the repository holds the symbolic link(s) examples outside examples/:" \
      "${standin}" STUB_OSV=list "STUB_SCANNED=go.mod shown/x/go.mod"
  done
done

printf 'scan-repo-files-probe: %d case(s), each passed or refused as named\n' "${cases}"
