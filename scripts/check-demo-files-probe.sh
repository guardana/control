#!/usr/bin/env bash
# shellcheck source-path=SCRIPTDIR
# The negative control of scripts/check-demo-files.sh. It stages the script,
# scripts/lib, .goreleaser.yaml and the demo's files in a tree with no .git,
# plants one thing per case in a fresh copy, and each case must pass or be
# refused as named and say why:
#   pass     the repository's own, with no .git and as a git work tree; a new
#            Go source of the demo with no src; the scenarios and attempts
#            matched by one src with a `*` for the directory
#   refused  a demo file no src matches; the scenarios and attempts left to a
#            `*.json` one directory up, which matches them only if `*` crosses
#            a `/`; a src under the demo that matches no file, or only Go
#            sources; call.sh given 0644 or no mode, or matched by a second
#            src at 0644; call.sh not executable on disk, and at 100644 in
#            git's index while executable on disk; no archive with id demo,
#            two of them, a demo archive with no files: or with no src; a
#            files: entry that is a bare string, holds a dst, or is a flow
#            list; a src with `**`, with a bracket, negation or extended
#            pattern bash would match and goreleaser would not, or with a `?`
#            standing for a `/`; a demo archive whose format or format override
#            is binary; each configuration goreleaser reads first; no
#            configuration; no demo file at all
set -euo pipefail

_PROBE_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" >/dev/null 2>&1 && pwd)"
# shellcheck source=lib/repo-files.sh
. "${_PROBE_DIR}/lib/repo-files.sh"

die() {
  printf 'check-demo-files-probe: %s\n' "$*" >&2
  exit 1
}

root="$(repo_root)"
command -v git >/dev/null 2>&1 || die "git is not on PATH, so the probe cannot run its git case"
demo=examples/vulnerable-mcp-agent
for file in scripts/check-demo-files.sh scripts/lib/repo-files.sh .goreleaser.yaml; do
  [[ -f "${root}/${file}" ]] || die "${file} is missing"
done

tmp="$(mktemp -d)"
trap 'rm -rf "${tmp}"' EXIT

# The caller's git configuration and a hook's environment could point git at
# another repository or change what it lists.
while IFS= read -r name; do
  unset "${name}"
done < <(git rev-parse --local-env-vars)
unset GIT_TEMPLATE_DIR
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null

pristine="${tmp}/pristine"
mkdir -p "${pristine}/scripts/lib"
cp "${root}/scripts/check-demo-files.sh" "${pristine}/scripts/"
cp "${root}/scripts/lib/repo-files.sh" "${pristine}/scripts/lib/"
cp "${root}/.goreleaser.yaml" "${pristine}/"
listed="$(repo_files "${demo}/*")" || die "repo_files could not list ${demo}"
others=0
while IFS= read -r rel; do
  [[ -n "${rel}" ]] || continue
  mkdir -p "${pristine}/$(dirname "${rel}")"
  cp "${root}/${rel}" "${pristine}/${rel}"
  [[ "${rel}" == *.go ]] || others=$((others + 1))
done <<<"${listed}"
# Listed first: in a gate-commit.sh export the root's files are the commit's
# list, while the staged copies below must be walked as trees with no .git.
unset REPO_FILES_LIST REPO_FILES_LIST_ROOT
[[ ${others} -gt 0 ]] || die "found no file of ${demo} but Go sources to stage"
[[ -f "${pristine}/${demo}/call.sh" ]] || die "${demo}/call.sh is not in the repository"
chmod 0755 "${pristine}/${demo}/call.sh"
if git -C "${pristine}" rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  die "the staging directory ${tmp} lies inside a git work tree, so the copy would not be read as a tree with no .git"
fi

case_dir="${tmp}/case"
config="${case_dir}/.goreleaser.yaml"
fresh() {
  rm -rf "${case_dir}"
  cp -Rp "${pristine}" "${case_dir}"
}

# edit <awk program>: rewrites the case's configuration; OLD and NEW reach the
# program through the environment, so awk reads no escape in them. The program
# sets done when it changed what it was meant to.
edit() {
  local program="$1"
  shift
  env "$@" awk "${program}"'
    END { if (!done) { print "no change made" > "/dev/stderr"; exit 1 } }' "${config}" >"${config}.new" ||
    die "a case's edit of the configuration found nothing to change ($*)"
  mv "${config}.new" "${config}"
}

# replace <exact line> <replacement>: the one line equal to the first.
replace() {
  local n
  n="$(grep -Fxc -- "$1" "${config}" || true)"
  [[ "${n}" -eq 1 ]] || die "want one line \"$1\" in the staged configuration, found ${n}"
  # shellcheck disable=SC2016 # the program's $0 is awk's
  edit '$0 == ENVIRON["OLD"] { print ENVIRON["NEW"]; done = 1; next } { print }' OLD="$1" NEW="$2"
}

# in_demo <exact line> <replacement>: the first such line after the demo archive's id.
in_demo() {
  # shellcheck disable=SC2016 # the program's $0 is awk's
  edit '$0 == "  - id: demo" { seen = 1 }
    seen && !done && $0 == ENVIRON["OLD"] { print ENVIRON["NEW"]; done = 1; next } { print }' OLD="$1" NEW="$2"
}

# drop <src>: the files: entry of that src, its src line and the lines below it.
drop() {
  # shellcheck disable=SC2016 # the program's $0 is awk's
  edit '$0 == "      - src: " ENVIRON["OLD"] { skip = 1; done = 1; next }
    skip && /^        / { next } { skip = 0; print }' OLD="$1"
}

# add <src> <mode>: an entry for that src before the demo's README entry.
add() {
  replace "      - src: ${demo}/README.md" "      - src: $1
        info: {owner: root, group: root, mode: $2, mtime: \"{{ .CommitDate }}\"}
      - src: ${demo}/README.md"
}

cases=0
# check <name> <pass|fail> <text the output must hold>
check() {
  local name="$1" want="$2" text="$3" rc=0 out
  out="$(bash "${case_dir}/scripts/check-demo-files.sh" 2>&1)" || rc=$?
  if [[ "${want}" == pass && ${rc} -ne 0 ]]; then
    die "${name}: refused (exit ${rc}), want a pass:"$'\n'"${out}"
  fi
  if [[ "${want}" == fail && ${rc} -eq 0 ]]; then
    die "${name}: passed, want a refusal:"$'\n'"${out}"
  fi
  [[ "${out}" == *"${text}"* ]] || die "${name}: the output does not say \"${text}\":"$'\n'"${out}"
  cases=$((cases + 1))
}

fresh
check "the repository's own" pass \
  "check-demo-files: ${others} file(s) of ${demo} (Go sources aside) each matched by one of"
check "the repository's own, no .git" pass "call.sh 0755 there and executable on disk, no .git"

fresh
git -C "${case_dir}" init -q --template=
git -C "${case_dir}" add -- scripts .goreleaser.yaml examples
check "the repository's own, in git" pass "call.sh 0755 there and executable in git"
git -C "${case_dir}" update-index --chmod=-x -- "${demo}/call.sh"
[[ -x "${case_dir}/${demo}/call.sh" ]] || die "call.sh lost its mode on disk; the git case would not be git's alone"
check "call.sh at 100644 in git" fail "${demo}/call.sh is mode 100644 in git, not 100755"

fresh
printf 'package main\n' >"${case_dir}/${demo}/extra.go"
check "a Go source with no src" pass "${others} file(s) of ${demo}"

fresh
printf 'notes\n' >"${case_dir}/${demo}/notes.txt"
check "a demo file no src matches" fail \
  "${demo}/notes.txt is in the repository and no src of the demo archive matches it"

fresh
drop "${demo}/scenarios/*.json"
drop "${demo}/attempts/*.json"
add "${demo}/*/*.json" 0644
check "a * for the directory" pass "${others} file(s) of ${demo}"

fresh
drop "${demo}/policy.json"
drop "${demo}/scenarios/*.json"
drop "${demo}/attempts/*.json"
add "${demo}/*.json" 0644
check "a * that would cross a /" fail \
  "${demo}/attempts/manifest.json is in the repository and no src of the demo archive matches it"

fresh
add "${demo}/missing.txt" 0644
check "a src that matches nothing" fail \
  "src ${demo}/missing.txt of the demo archive matches no file of ${demo} (Go sources aside)"

fresh
add "${demo}/*.go" 0644
check "a src that matches only Go sources" fail \
  "src ${demo}/*.go of the demo archive matches no file of ${demo} (Go sources aside)"

fresh
in_demo '        info: {owner: root, group: root, mode: 0755, mtime: "{{ .CommitDate }}"}' \
  '        info: {owner: root, group: root, mode: 0644, mtime: "{{ .CommitDate }}"}'
check "call.sh at 0644 in the configuration" fail \
  "src ${demo}/call.sh gives ${demo}/call.sh mode 0644, not 0755"

fresh
in_demo '        info: {owner: root, group: root, mode: 0755, mtime: "{{ .CommitDate }}"}' ''
check "call.sh with no mode" fail "src ${demo}/call.sh gives ${demo}/call.sh no mode, and it needs 0755"

fresh
add "${demo}/*.sh" 0644
check "call.sh matched again at 0644" fail "src ${demo}/*.sh gives ${demo}/call.sh mode 0644, not 0755"

fresh
chmod 0644 "${case_dir}/${demo}/call.sh"
check "call.sh not executable on disk" fail "${demo}/call.sh is not executable"

fresh
replace "  - id: demo" "  - id: demos"
check "no archive with id demo" fail \
  ".goreleaser.yaml has no archive with id demo; found archive id(s): default demos"

fresh
replace "  - id: default" "  - id: demo"
check "two archives with id demo" fail "a second archive has id demo"

fresh
in_demo "    files:" "    filez:"
check "a demo archive with no files:" fail "the archive with id demo in .goreleaser.yaml has no files:"

fresh
# shellcheck disable=SC2016 # the program's $0 is awk's
edit '$0 == "  - id: demo" { seen = 1 }
  seen && $0 == "    files:" { print; drop = 1; done = 1; next }
  drop && /^      / { next } { drop = 0; print }'
check "a demo archive with no src" fail "the demo archive's files: in .goreleaser.yaml lists no src"

fresh
replace "      - src: ${demo}/README.md" "      - ${demo}/README.md"
check "a files: entry that is a bare string" fail \
  "the demo archive's files: holds \"- ${demo}/README.md\", a shape this check does not read"

fresh
replace "      - src: ${demo}/demo.yaml" "      - src: ${demo}/demo.yaml
        dst: elsewhere/demo.yaml"
check "a files: entry with a dst" fail "holds dst:, which this check does not read"

fresh
in_demo "    files:" "    files: [LICENSE]"
check "a flow list for files:" fail "the demo archive's files: holds \"[LICENSE]\" on its own line, not a block list"

fresh
replace "      - src: ${demo}/scenarios/*.json" "      - src: ${demo}/**/*.json"
check "a src with **" fail "src ${demo}/**/*.json uses a pattern this check does not read"

# Each of these matches a file of the demo in bash's [[ == ]] and none in
# goreleaser's glob.
for pattern in "scenarios/[^x]*.json" "*.@(md|yaml)" "[[:alpha:]]*.json"; do
  fresh
  add "${demo}/${pattern}" 0644
  check "a src with ${pattern}" fail "src ${demo}/${pattern} holds"
done

fresh
replace "      - src: ${demo}/scenarios/*.json" "      - src: ${demo}/scenarios?*.json"
check "a ? that would cross a /" fail \
  "${demo}/scenarios/allow.json is in the repository and no src of the demo archive matches it"

fresh
in_demo "    formats: [tar.gz]" "    formats: [binary]"
check "a demo archive of format binary" fail "the demo archive's format is binary (\"formats: [binary]\"), which packs no files:"

fresh
in_demo "    formats: [tar.gz]" "    formats: [tar.gz]
    format_overrides:
      - goos: windows
        formats: [binary]"
check "a demo archive with a binary override" fail \
  "the demo archive's format is binary (\"formats: [binary]\"), which packs no files:"

for earlier in .config/goreleaser.yml .config/goreleaser.yaml .goreleaser.yml; do
  fresh
  mkdir -p "$(dirname "${case_dir}/${earlier}")"
  cp "${config}" "${case_dir}/${earlier}"
  check "${earlier} beside the configuration" fail "${earlier} exists, and goreleaser reads it before .goreleaser.yaml"
done

fresh
rm "${config}"
check "no configuration" fail ".goreleaser.yaml is missing"

fresh
rm -rf "${case_dir:?}/${demo}"
check "no demo file" fail "found no file of ${demo} to look for"

printf 'check-demo-files-probe: %d case(s), each passed or refused as named\n' "${cases}"
