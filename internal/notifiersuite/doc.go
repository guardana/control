// Package notifiersuite holds a notifier program to the notifier/v1alpha1
// suite: it starts the program once per case, as notify does, against a
// stand-in for its service on this machine, and judges what the program did
// and what reached the stand-in. It proves nothing about the service itself.
package notifiersuite
