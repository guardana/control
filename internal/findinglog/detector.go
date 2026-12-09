package findinglog

import (
	findingv1alpha1 "github.com/guardana/control/api/gen/go/guardana/control/finding/v1alpha1"
	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/canon"
	"github.com/guardana/control/internal/detector"
)

// sourceOf reports whether the record's source is one its detector may
// write: deterministic for the built-in detector and every record that names
// none, any named source for a detector outside the product, whose
// descriptor caps it where the record is imported.
func sourceOf(r *findingv1alpha1.FindingRecord) bool {
	s := r.GetFinding().GetSource()
	if id := r.GetDetector().GetDetectorId(); id == "" || id == detector.Builtin {
		return s == controlv1.FindingSource_FINDING_SOURCE_DETERMINISTIC
	}
	return known(int32(s), controlv1.FindingSource_name)
}

// checkLogFinding holds a finding to the log supervision writes, which holds
// the built-in detector's findings alone: a record of a detector outside the
// product is refused there, whatever CheckFinding makes of it.
func checkLogFinding(r *findingv1alpha1.FindingRecord) error {
	if id := r.GetDetector().GetDetectorId(); id != "" && id != detector.Builtin {
		return fieldError("detector.detector_id: not the built-in detector, whose findings alone this log holds")
	}
	return checkFinding(r)
}

// checkDetector holds a "0.4" record to its detector: named whole, the
// built-in one as checkBuiltin says and any other as checkOutside says.
func checkDetector(r *findingv1alpha1.FindingRecord) error {
	d := r.GetDetector()
	pack := d.GetRulePack()
	switch {
	case d == nil:
		return fieldError(`detector: required on a "0.4" record`)
	case d.GetDetectorId() == "":
		return fieldError("detector.detector_id: required")
	case d.GetVersion() == "":
		return fieldError("detector.version: required")
	case pack == nil || pack.GetPackId() == "" || pack.GetVersion() == "" || !canon.ValidDigest(pack.GetDigest()):
		return fieldError(`detector.rule_pack: not an id, a version and "sha256:" and 64 lowercase hex digits`)
	case d.GetDetectorId() == detector.Builtin:
		return checkBuiltin(r)
	}
	return checkOutside(r)
}

// checkOutside holds a record of a detector outside the product: an id of
// one spelling, its descriptor's digest, no supervised run and no procedure,
// whose steps are the built-in detector's, and the finding id of its domain
// over the record's members. Its rule ids are its own.
func checkOutside(r *findingv1alpha1.FindingRecord) error {
	d, f := r.GetDetector(), r.GetFinding()
	switch {
	case !detector.OutsideID(d.GetDetectorId()):
		return fieldError("detector.detector_id: not 1 to 64 bytes of [a-z0-9._-] starting with a letter or digit")
	case !canon.ValidDigest(d.GetDescriptorDigest()):
		return fieldError(`detector.descriptor_digest: not "sha256:" and 64 lowercase hex digits`)
	case r.GetSupervisedRunId() != "":
		return fieldError("supervised_run_id: set on a finding of a detector outside the product")
	case r.GetProcedure() != nil:
		return fieldError("procedure: set on a finding of a detector outside the product")
	case f.GetFindingId() != detector.ID(d.GetDetectorId(), r.GetTenantId(), r.GetProjectId(), f.GetRunId(), f.GetRuleId(), f.GetRuleVersion(), r.GetAnchor()):
		return fieldError("finding.finding_id: not the id of its detector, tenant, project, run, rule and anchor")
	}
	return nil
}

// checkBuiltin holds a record of the built-in detector: its own rule pack at
// the detector's version, no descriptor, the run it supervised, a procedure,
// and the finding id over those.
func checkBuiltin(r *findingv1alpha1.FindingRecord) error {
	d, p, f := r.GetDetector(), r.GetProcedure(), r.GetFinding()
	switch {
	case d.GetRulePack().GetPackId() != detector.BuiltinPack:
		return fieldError("detector.rule_pack.pack_id: not the built-in detector's rule pack")
	case d.GetVersion() != d.GetRulePack().GetVersion():
		return fieldError("detector.version: not the version of the built-in detector's rule pack")
	case d.GetDescriptorDigest() != "":
		return fieldError("detector.descriptor_digest: set on a finding of the built-in detector")
	case !prefixedHex(r.GetSupervisedRunId(), "run-"):
		return fieldError(`supervised_run_id: not "run-" and 32 lowercase hex digits`)
	case p == nil:
		return fieldError("procedure: required on a finding of the built-in detector")
	}
	if f.GetFindingId() != detector.BuiltinID(r.GetTenantId(), r.GetProjectId(), r.GetSupervisedRunId(), p.GetProcedureId(), p.GetVersion(),
		f.GetRuleId(), f.GetRuleVersion(), r.GetAnchor()) {
		return fieldError("finding.finding_id: not the id of its tenant, project, supervised run, procedure, rule and anchor")
	}
	return nil
}
