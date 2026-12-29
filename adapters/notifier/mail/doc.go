// Package mail turns one notice's message into a mail and hands it to an SMTP
// server once. A login goes out only inside TLS, a server that cannot give
// what was asked for gets nothing, and only its clean answer to the whole
// message means that it took it.
package mail
