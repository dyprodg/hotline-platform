package api

import "embed"

// Fixtures holds one example per contract shape (fixtures/*.json). The stub
// crm-service answers with them, the front end develops against them and
// fixtures_test.go decodes every one strictly, so they cannot drift from the
// types.
//
//go:embed fixtures/*.json
var Fixtures embed.FS
