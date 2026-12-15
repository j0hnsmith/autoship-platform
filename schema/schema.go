// Package schema holds the JSON Schemas of the platform's config files. They
// are embedded, so the validator finds them whatever folder it is run from.
package schema

import _ "embed"

// Autoship is the schema of an app's autoship.yaml.
//
//go:embed autoship.schema.json
var Autoship []byte

// Namespaces is the schema of namespaces.yaml, the registry in this repo.
//
//go:embed namespaces.schema.json
var Namespaces []byte
