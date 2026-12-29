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

  plant zz_found_test.go <<'EOF'
package nested

import "testing"

func FuzzProbeFound(f *testing.F) {
	f.Add(1)
	f.Fuzz(func(t *testing.T, n int) {
		if n != 1 {
			t.Fatal("probe-fuzz-found")
		}
	})
}
EOF
  run fail fuzz-smoke "planted, an input the engine finds"
  expect "probe-fuzz-found"
  expect "fuzz-smoke: FuzzProbeFound failed" "./${nested}/testdata/fuzz/FuzzProbeFound/"
  expected=$((expected + 1))
  if ! grep -qs 'go test fuzz' "${copy}/${nested}/testdata/fuzz/FuzzProbeFound/"*; then
    printf 'check-modules-probe: make %s left no failing input in the tree\n' "${label}" >&2
    failures=$((failures + 1))
  fi
  rm -rf "${copy}/${nested}/zz_found_test.go" "${copy}/${nested}/testdata/fuzz"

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

  probe_fuzz_reports
}

# probe_fuzz_reports: fuzz-smoke over report lines a planted TestMain prints in
# the engine's place, since a real engine stands still only by chance.
probe_fuzz_reports() {
  mkdir -p "${copy}/${nested}/forged"
  plant forged/forged_test.go <<'EOF'
package forged

import (
	"flag"
	"fmt"
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	flag.Parse()
	if flag.Lookup("test.fuzz").Value.String() == "" {
		os.Exit(m.Run())
	}
	report, err := os.ReadFile("report.txt")
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	fmt.Println("=== RUN   FuzzForged")
	fmt.Println("probe-forged: told to minimize for", flag.Lookup("test.fuzzminimizetime").Value)
	fmt.Printf("%s--- PASS: FuzzForged (1.00s)\nPASS\n", report)
	os.Exit(0)
}

func FuzzForged(f *testing.F) {
	f.Fuzz(func(t *testing.T, _ int) {})
}
EOF

  plant forged/report.txt <<'EOF'
fuzz: elapsed: 0s, gathering baseline coverage: 0/9 completed
fuzz: elapsed: 3s, gathering baseline coverage: 4/9 completed
fuzz: elapsed: 4s, gathering baseline coverage: 9/9 completed, now fuzzing with 10 workers
fuzz: elapsed: 6s, execs: 10 (2/sec), new interesting: 0 (total: 9)
fuzz: elapsed: 9s, execs: 11 (0/sec), new interesting: 0 (total: 9)
fuzz: elapsed: 10s, execs: 11 (0/sec), new interesting: 0 (total: 9)
EOF
  run pass fuzz-smoke "forged, a slow run that executed to the end"
  expect "fuzz-smoke: ./${nested}/forged FuzzForged for 1s"
  expect "probe-forged: told to minimize for 1x"
  expect "fuzz-smoke: 3 target(s) run for 1s each"

  plant forged/report.txt <<'EOF'
fuzz: elapsed: 0s, gathering baseline coverage: 2/2 completed, now fuzzing with 10 workers
fuzz: elapsed: 3s, execs: 2 (1/sec), new interesting: 0 (total: 2)
fuzz: elapsed: 6s, execs: 900 (299/sec), new interesting: 1 (total: 3)
fuzz: elapsed: 10s, execs: 1500 (150/sec), new interesting: 1 (total: 3)
EOF
  run fail fuzz-smoke "forged, a run that stood still from the start"
  expect "FuzzForged: the fuzzing engine stood still, 2 execution(s) at 0s and 2 at 3s"

  plant forged/report.txt <<'EOF'
fuzz: elapsed: 0s, gathering baseline coverage: 2/2 completed, now fuzzing with 10 workers
fuzz: elapsed: 3s, execs: 22 (7/sec), new interesting: 0 (total: 2)
fuzz: elapsed: 6s, execs: 22 (0/sec), new interesting: 0 (total: 2)
fuzz: elapsed: 9s, execs: 108594 (36184/sec), new interesting: 1 (total: 3)
fuzz: elapsed: 10s, execs: 118594 (9999/sec), new interesting: 1 (total: 3)
EOF
  run fail fuzz-smoke "forged, a run that stood still in the middle"
  expect "FuzzForged: the fuzzing engine stood still, 22 execution(s) at 3s and 22 at 6s"

  plant forged/report.txt <<'EOF'
fuzz: elapsed: 0s, gathering baseline coverage: 7/7 completed, now fuzzing with 10 workers
fuzz: elapsed: 3s, execs: 103619 (34528/sec), new interesting: 11 (total: 18)
fuzz: elapsed: 6s, execs: 279272 (58551/sec), new interesting: 19 (total: 26)
fuzz: elapsed: 9s, execs: 298050 (6260/sec), new interesting: 21 (total: 28)
fuzz: elapsed: 11s, execs: 298050 (0/sec), new interesting: 21 (total: 28)
EOF
  run fail fuzz-smoke "forged, a run that stood still at the end"
  expect "FuzzForged: the fuzzing engine stood still, 298050 execution(s) at 9s and 298050 at 11s"

  plant forged/report.txt <<'EOF'
fuzz: elapsed: 57s, execs: 700 (12/sec), new interesting: 1 (total: 3)
fuzz: elapsed: 1m0s, execs: 700 (0/sec), new interesting: 1 (total: 3)
fuzz: elapsed: 1m1s, execs: 800 (99/sec), new interesting: 1 (total: 3)
EOF
  run fail fuzz-smoke "forged, a run that stood still over a minute's end"
  expect "FuzzForged: the fuzzing engine stood still, 700 execution(s) at 57s and 700 at 1m0s"

  plant forged/report.txt <<'EOF'
fuzz: elapsed: 3.0s, execs: 22 (7/sec), new interesting: 0 (total: 2)
fuzz: elapsed: 6.0s, execs: 22 (0/sec), new interesting: 0 (total: 2)
EOF
  run fail fuzz-smoke "forged, times the script cannot read"
  expect "fuzz-smoke: cannot read the reports of ./${nested}/forged FuzzForged"
  rm -rf "${copy:?}/${nested:?}/forged"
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
