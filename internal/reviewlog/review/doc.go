// Package review holds the finding review format, finding-review/v1alpha1,
// and the grouping of findings a group review binds. A review records an
// operator's review state of one finding or of one group of findings, the
// finding verdicts it saw and the revision it makes; it changes no verdict
// and grants nothing. A group review names its members and binds them by a
// digest over their finding ids, so it never covers a finding that joins the
// group later. An operator signs a review's statement, its body with a
// group's members replaced by a digest over them, so a group at its bound is
// signed within an authenticator's statement bound.
//
// The package's own code reads no clock, file, network or randomness: every
// time it records is an argument. Its purity test holds each non-test file to
// a list of the imports it may name.
package review
