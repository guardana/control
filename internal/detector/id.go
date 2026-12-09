package detector

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
)

// Builtin is the id of the detector the product carries, supervision. No
// descriptor may name it.
const Builtin = "supervise"

// The domains of the two finding ids, apart from each other and from every
// other SHA-256 the product takes.
const (
	builtinDomain  = "finding-id:1"
	detectorDomain = "finding-id:detector:1"
)

// BuiltinID is the id of a finding of the built-in detector: "fnd-" and the
// first 32 lowercase hex digits of SHA-256 over its domain, the tenant,
// project and supervised run, the procedure's id and version, the rule's id
// and version and the anchor's fields, each after its length as eight
// big-endian bytes.
func BuiltinID(tenant, project, run, procedureID, procedureVersion, ruleID, ruleVersion string, anchor []string) string {
	return hashID(append([]string{builtinDomain, tenant, project, run, procedureID, procedureVersion, ruleID, ruleVersion}, anchor...))
}

// ID is the id of a finding of a detector outside the product: BuiltinID's
// form under its own domain, over the detector's id, the tenant, project and
// run, the rule's id and version and the anchor's fields. What the finding
// rests on, its verdict and its rule pack are left out, so more evidence of
// one finding keeps its id.
func ID(detectorID, tenant, project, run, ruleID, ruleVersion string, anchor []string) string {
	return hashID(append([]string{detectorDomain, detectorID, tenant, project, run, ruleID, ruleVersion}, anchor...))
}

func hashID(fields []string) string {
	h := sha256.New()
	var n [8]byte
	for _, s := range fields {
		binary.BigEndian.PutUint64(n[:], uint64(len(s)))
		h.Write(n[:])
		h.Write([]byte(s))
	}
	return "fnd-" + hex.EncodeToString(h.Sum(nil)[:16])
}
