// Package healthanswer reads the health answer a gateway gives on /healthz and
// on its health socket. It reads one schema by that schema's own members and
// refuses any other; it judges nothing the answer says.
package healthanswer
