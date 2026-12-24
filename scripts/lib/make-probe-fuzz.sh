#!/usr/bin/env bash
# shellcheck disable=SC2154 # the variables named below are the caller's
# The planted fuzz targets and the refused trees of
# scripts/check-modules-probe.sh, over the make runs of make-probe.sh. Sourced,
# not run, by a caller under `set -euo pipefail`. The caller defines copy (the
# staged tree), nested (its nested module), goversion, write and plant.

# probe_fuzz_plants: fuzz-smoke and fuzz-list over one planted fuzz target at a
# time in the nested module.
probe_fuzz_plants() {
  plant zz_fuzz_test.go <<'EOF'
package nested

import "testing"

func FuzzProbePlanted(f *testing.F) {
	f.Add(1)
	f.Fuzz(func(t *testing.T, _ int) {
		t.Fatal("probe-fuzz-planted")
	})
}
EOF
  run fail fuzz-smoke planted
  expect "probe-fuzz-planted"
  expect "fuzz-smoke: FuzzProbePlanted failed" "./${nested}/testdata/fuzz/FuzzProbePlanted/"
  rm -rf "${copy}/${nested}/zz_fuzz_test.go" "${copy}/${nested}/testdata/fuzz"

  plant zz_fuzz_constrained_test.go <<'EOF'
//go:build ignore

package nested

import "testing"

func FuzzProbeConstrained(f *testing.F) {}

func /* a comment before the name */ FuzzProbeCommented(f *testing.F) {}
EOF
  run fail fuzz-smoke "planted, left out by a build constraint"
  expect "fuzz-smoke: ./${nested} FuzzProbeConstrained is not compiled on"
  expect "fuzz-smoke: 2 of 4 target(s) not compiled on"
  run fail fuzz-list "planted, left out by a build constraint"
  expect "fuzz-smoke: ./${nested} FuzzProbeCommented is not compiled on"
  expect "fuzz-smoke: 2 of 4 target(s) not compiled on"
  rm -f "${copy:?}/${nested:?}/zz_fuzz_constrained_test.go"

  mkdir -p "${copy}/${nested}/hidden"
  plant hidden/hidden_test.go <<'EOF'
package hidden

import "testing"

func /* a comment before the name */ FuzzProbeHidden(f *testing.F) {
	f.Add(1)
	f.Fuzz(func(t *testing.T, _ int) {
		t.Fatal("probe-fuzz-hidden")
	})
}
EOF
  run fail fuzz-smoke "planted, a comment before the name"
  expect "probe-fuzz-hidden"
  expect "fuzz-smoke: FuzzProbeHidden failed" "./${nested}/hidden/testdata/fuzz/FuzzProbeHidden/"
  rm -rf "${copy:?}/${nested:?}/hidden"

  mkdir -p "${copy}/${nested}/unread"
  plant unread/unread_test.go <<'EOF'
package unread

import "testing"

func FuzzProbeUnread(f *testing.F) {
	f.Add(1)
	f.Fuzz(func(t *testing.T, _ int) {})
}
EOF
  chmod 000 "${copy}/${nested}/unread/unread_test.go"
  if [[ -r "${copy}/${nested}/unread/unread_test.go" ]]; then
    printf 'check-modules-probe: SKIP fuzz-smoke over a test file it cannot read: this user reads a file of mode 000\n'
  else
    run fail fuzz-smoke "planted, a test file it cannot read"
    expect "fuzz-smoke: cannot read ${nested}/unread/unread_test.go"
  fi
  chmod 0644 "${copy}/${nested}/unread/unread_test.go"
  rm -rf "${copy:?}/${nested:?}/unread"
}

# probe_refused_trees: every target refuses, through the module list, a tree
# whose modules it cannot list.
probe_refused_trees() {
  local target globbed="examples/n[x]"
  local gate=(vet test test-race lint tidy-check fuzz-list fuzz-smoke)

  mv "${copy}/go.mod" "${copy}/go.mod.aside"
  for target in "${gate[@]}"; do
    run fail "${target}" "no root go.mod"
    expect "go_modules: no go.mod at the repository root"
  done
  mv "${copy}/go.mod.aside" "${copy}/go.mod"

  mkdir -p "${copy}/examples/nx" "${copy}/${globbed}"
  write examples/nx/README.txt <<'EOF'
A directory the name examples/n[x] matches as a glob.
EOF
  write "${globbed}/go.mod" <<EOF
module example.com/globbed

go ${goversion}
EOF
  write "${globbed}/globbed.go" <<'EOF'
// Package globbed holds a vet finding the loop must not skip.
package globbed

import "fmt"

// Vet holds the planted vet finding.
func Vet() string { return fmt.Sprintf("%d", "probe-globbed") }
EOF
  for target in "${gate[@]}"; do
    run fail "${target}" "module named with a glob"
    expect "go_modules: refusing module directory ${globbed}"
  done
  rm -rf "${copy:?}/${globbed}" "${copy}/examples/nx"

  mkdir -p "${copy}/examples/upper"
  write examples/upper/GO.MOD <<EOF
module example.com/upper

go ${goversion}
EOF
  for target in "${gate[@]}"; do
    run fail "${target}" "GO.MOD"
    expect "go_modules: examples/upper/GO.MOD is a go.mod in another case"
  done
  rm -rf "${copy}/examples/upper"
}
