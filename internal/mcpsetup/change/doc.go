// Package change plans the change of one server entry in a project's MCP
// configuration file, so that the agent client reaches that server through a
// plane. A plan is data made from the file's bytes, an inventory and one
// plane's configuration: it names what it was made from, what it changes and
// what stays outside the plane, and holds no argument, value or credential.
// What is not known of the change makes a plan that cannot be applied, never
// one that can. Apply makes the change and Undo takes it back, each only while
// the file is as the plan says; the old file is kept in a backup, which is the
// one thing here that holds what the file did.
package change
