// Package reviewlog keeps the reviews log: the reviews of the findings of
// one tenant and project, each line one review of the finding-review format
// of internal/reviewlog/review, under the record log port. The log is a
// directory of segments, named by a log id its manifest holds and of the kind
// LogKind, appended to by one writer holding it.
//
// Each review makes one revision of its target, a finding or a group: the
// writer takes revision n only over revision n-1 of that target as the
// segments not pruned hold it, and revision 1 only of a target they hold no
// review of, on a log none of whose segments was pruned. A base it does not
// hold is refused, never counted as a first review: a pruned segment may
// have held the target's history.
//
// Nothing in a plane, a reaction, a stop list or an approval reads this log;
// a review changes no verdict and grants nothing.
package reviewlog
