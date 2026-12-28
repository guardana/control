// Package mcpsetup reads an agent client's MCP configuration file, replaces
// the value of one server entry in it and leaves every other byte as it was,
// and renders an entry so that no argument, value or credential is repeated.
// It works on bytes it is handed: it opens no file, starts no server and knows
// no client. A caller names the member that holds a file's servers.
package mcpsetup
