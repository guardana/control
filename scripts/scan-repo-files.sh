#!/usr/bin/env bash
# shellcheck source-path=SCRIPTDIR
# The secret scan and the dependency scan, over the files the repository holds
# and nothing else. Both tools walk whatever directory they are given, ignored
# and excluded directories included, so they read a staged copy, and the first
# line says how many files it holds: in a git work tree, what repo_files lists;
# in a tree with no .git, which is an export and holds only tracked files,
# every file.
#
#   scan-repo-files.sh                        the gate: the secret scan over
#                                             the whole copy, the dependency
#                                             scan over it without examples/
#   scan-repo-files.sh --advisories product   the gate's dependency scan alone
#   scan-repo-files.sh --advisories examples  the dependency scan of examples/
#                                             alone
#
# The lockfiles under examples/ pin other parties' software that no release
# ships, so an advisory against one is no reason to refuse a change to the
# product. The gate names those it leaves out, and `make security-examples`
# reads them.
#
# Neither takes a setting from the tree it scans. Each discovers files there
# that would decide its result without anyone who owns the scan seeing them:
#   gitleaks     reads scripts/gitleaks.toml rather than a .gitleaks.toml or
#                the environment, honours no gitleaks:allow comment and reads
#                no ignore list. It reads a .gitleaksignore at the root of the
#                tree it scans whatever --gitleaks-ignore-path says, so that
#                file is refused.
#   osv-scanner  reads an empty configuration rather than any osv-scanner.toml,
#                and the files .gitignore names as well.
#
# osv-scanner passes over a lockfile it cannot parse or does not recognise, so
# its output must hold a "Scanned" line for each go.mod, uv.lock and
# package-lock.json repo_files lists in the scan's scope, and no such file at
# all fails the scan. Outside examples/, so does a line for a file under it.
#
# Leaving examples/ out holds only while no build of the product takes a pin
# from there, so two things that would let one are refused: a go.work, in every
# scope, and outside examples/ any symbolic link, whatever it points at, in the
# gate and the product scope.
# scripts/scan-repo-files-probe.sh is the negative control.
set -euo pipefail

_SCAN_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" >/dev/null 2>&1 && pwd)"
# shellcheck source=lib/repo-files.sh
. "${_SCAN_DIR}/lib/repo-files.sh"

die() {
  printf 'scan-repo-files: %s\n' "$*" >&2
  exit 1
}

case "$#:${1-}:${2-}" in
  0::) scope=gate tools="gitleaks osv-scanner" ;;
  2:--advisories:product) scope=product tools=osv-scanner ;;
  2:--advisories:examples) scope=examples tools=osv-scanner ;;
  *) die "usage: scripts/scan-repo-files.sh [--advisories product|examples]" ;;
esac

for tool in ${tools}; do
  command -v "${tool}" >/dev/null 2>&1 || die "${tool} is not on PATH, so the scan cannot run"
done

listed="$(repo_files go.mod '*/go.mod' uv.lock '*/uv.lock' package-lock.json '*/package-lock.json')" ||
  die "repo_files could not list the lockfiles"
outside=""
under=""
while IFS= read -r file; do
  case "${file}" in
    "") ;;
    examples/*) under+="${file}"$'\n' ;;
    *) outside+="${file}"$'\n' ;;
  esac
done <<<"${listed}"
if [[ "${scope}" == examples ]]; then
  lockfiles="${under%$'\n'}"
  where="under examples/"
else
  lockfiles="${outside%$'\n'}"
  where="outside examples/"
fi
[[ -n "${lockfiles}" ]] ||
  die "repo_files lists no go.mod, uv.lock or package-lock.json ${where}, so the dependency scan would read nothing"

copy="$(mktemp -d)"
no_ignore_list="$(mktemp -d)"
osv_log="$(mktemp)"
trap 'rm -rf "${copy}" "${no_ignore_list}" "${osv_log}"' EXIT
staged="$(repo_stage "${copy}")"
[[ "${staged}" -gt 0 ]] || die "repo_stage copied no files"
if repo_is_work_tree; then
  from="repo_files"
else
  from="every file of this tree, which has no .git"
fi
printf 'scan-repo-files: %s file(s) staged from %s; scanning that copy only\n' "${staged}" "${from}"

# Judged on the copy, which holds every file in a tree with no .git too, where
# repo_files lists neither a go.work nor a link.
workspaces="$(cd "${copy}" && find . -name go.work ! -type d | sed 's|^\./||' | LC_ALL=C sort | tr '\n' ' ')" ||
  die "could not search the copy for a go.work"
[[ -z "${workspaces}" ]] ||
  die "the repository holds ${workspaces% }: a Go workspace lets one module's go.mod choose the versions another is built with, so a build could use a pin this scan reports as not read"
if [[ "${scope}" != examples ]]; then
  links="$(cd "${copy}" && find . -type l ! -path './examples/*' | sed 's|^\./||' | LC_ALL=C sort | tr '\n' ' ')" ||
    die "could not search the copy for symbolic links"
  [[ -z "${links}" ]] ||
    die "the repository holds the symbolic link(s) ${links% } outside examples/: a build that follows one could use a lockfile this scan does not read"
fi

if [[ "${scope}" == gate ]]; then
  if [[ -e "${copy}/.gitleaksignore" ]]; then
    die "the repository holds .gitleaksignore, and the secret scan takes no ignore list from the tree it scans; except a finding that is not a secret in scripts/gitleaks.toml"
  fi
  gitleaks dir --no-banner --redact --config "${_SCAN_DIR}/gitleaks.toml" \
    --ignore-gitleaks-allow --gitleaks-ignore-path "${no_ignore_list}" "${copy}"
fi

# examples/ leaves the copy before osv-scanner reads it, and only here, once
# the secret scan has read it.
osv_input="${copy}"
if [[ "${scope}" == examples ]]; then
  osv_input="${copy}/examples"
else
  rm -rf "${copy}/examples"
fi
rc=0
osv-scanner scan source -r --no-ignore --config /dev/null "${osv_input}" 2>&1 | tee "${osv_log}" || rc=$?
[[ ${rc} -eq 0 ]] || die "osv-scanner exited ${rc}"

unread=""
count=0
while IFS= read -r file; do
  count=$((count + 1))
  grep -qF -- "Scanned ${copy}/${file} file " "${osv_log}" || unread+="${unread:+, }${file}"
done <<<"${lockfiles}"
[[ -z "${unread}" ]] ||
  die "osv-scanner printed no 'Scanned' line for ${unread}, so it did not read every lockfile repo_files lists ${where}"
if [[ "${scope}" != examples ]]; then
  # grep's 1 is no such line; any other failure, or a line found, refuses.
  strays="$(grep -F -- "Scanned ${copy}/examples/" "${osv_log}")" || [[ $? -eq 1 ]] ||
    die "could not search ${osv_log}"
  if [[ -n "${strays}" ]]; then
    strays="$(printf '%s\n' "${strays}" | sed -e "s|^Scanned ${copy}/||" -e 's| file and found .*$||' |
      LC_ALL=C sort | tr '\n' ' ')" || strays="a file it could not name "
    die "osv-scanner read ${strays% }, which is outside this scan's scope"
  fi
fi
# A file read as holding no package was not understood, listed above or not:
# every advisory against what it pins would go unreported.
# grep's 1 is no such line; any other failure, or a line found, refuses.
zero="$(grep -E '^Scanned .* file and found 0 packages?$' "${osv_log}")" || [[ $? -eq 1 ]] ||
  die "could not search ${osv_log}"
if [[ -n "${zero}" ]]; then
  empty="$(printf '%s\n' "${zero}" | sed -e "s|^Scanned ${copy}/||" -e 's| file and found 0 packages*$||' |
    LC_ALL=C sort | tr '\n' ' ')" || empty="a file it could not name "
  die "osv-scanner found no package in ${empty% }, so it read none of what that file pins"
fi
left_out=""
if [[ "${scope}" != examples ]]; then
  left_out="; it lists no go.mod, uv.lock or package-lock.json under examples/"
  [[ -z "${under}" ]] ||
    left_out="; not read: $(printf '%s' "${under%$'\n'}" | tr '\n' ' '), which make security-examples reads, nightly"
fi
printf 'scan-repo-files: osv-scanner read each of the %d lockfile(s) repo_files lists %s: %s%s\n' \
  "${count}" "${where}" "$(printf '%s' "${lockfiles}" | tr '\n' ' ')" "${left_out}"
