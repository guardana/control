// Package proclog imports a log of the processes started on an agent's host,
// written as JSON lines, as process observations.
//
// The descriptor names which top-level member of a line holds the time, the
// process id, the parent process id, the executable and the user, and the
// importer reads those members and no other: arguments, environment and
// working directory, which a command line can carry a secret in, are skipped
// unread at every setting, never copied. A line that is not one JSON object,
// that repeats a member, that has no time it can read, or whose executable is
// not an absolute, clean path observe.ValidExecutable takes is refused and
// counted by reason; a malformed process id, parent process id or user is
// dropped and counted, and its line kept. A process names no run, so a
// refused line casts no doubt on one.
//
// It is pure: it reads only the reader it is given and takes the receive time
// as an argument. See ADR-0095.
package proclog
