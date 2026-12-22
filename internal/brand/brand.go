// Package brand holds the product name shown to people.
//
// A few internal identifiers keep the old "vet" name on purpose, because
// renaming them would lose data or sign people out: the database file, the
// encryption key label, cookie names, the API key prefix, the app name in
// backup manifests and browser storage keys.
package brand

// Name is the product name.
const Name = "Drivestead"
