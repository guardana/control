// Package inventory lists the MCP servers in the configuration files of the
// agent clients the clients package knows. It opens those files and nothing
// else, writes nothing and starts nothing. A file that is absent or refused is
// listed as that, never as a file without servers, and a server's entry is
// listed without its arguments, its values and its credentials.
package inventory
