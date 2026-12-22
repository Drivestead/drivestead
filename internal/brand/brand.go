// Package brand holds the product name shown to people.
//
// Internal identifiers (the module path, the binary, VET_ settings, cookie,
// database and backup file names) are deliberately not derived from it, so
// renaming the product never breaks a session, a key or an old backup.
package brand

// Name is the product name.
const Name = "Drivestead"
