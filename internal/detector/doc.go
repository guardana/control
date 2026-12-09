// Package detector holds what admits a detector outside the product and what
// it writes: the descriptor an authority signs to admit it, the batch of
// findings the detector signs, the rank that caps a finding's source, and
// the finding ids of both the built-in detector and the others. It is pure:
// it reads no clock, file, network or process, and every check takes what it
// judges against as an argument.
package detector
