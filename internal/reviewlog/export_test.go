package reviewlog

import "context"

// AppendRaw appends lines to l's segments unread, as many bytes at once as a
// test needs to reach a bound.
func (l *Log) AppendRaw(ctx context.Context, lines []byte) error { return l.rl.Append(ctx, lines) }
