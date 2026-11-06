package osv

import "encoding/json"

// Finding is what a record says about how it applies to its package, where
// its source states it: Homebrew's records name the bundled component
// (ecosystem_specific.resource) a finding is against, and how sure the match
// to the formula is (database_specific.confidence: low, medium or high).
type Finding struct {
	// Component is the component the package bundles that the record is
	// against; empty when it is against the package itself.
	Component string
	// Confidence is the source's own, or empty when it states none.
	Confidence string
}

// FindingOf reads rec's Finding. A field that is absent or not the expected
// shape is left empty.
func FindingOf(rec AffectedRecord) Finding {
	var f Finding
	var eco struct {
		Resource string `json:"resource"`
	}
	if len(rec.Affected.EcosystemSpecific) > 0 && json.Unmarshal(rec.Affected.EcosystemSpecific, &eco) == nil {
		f.Component = eco.Resource
	}
	var db struct {
		Confidence string `json:"confidence"`
	}
	if len(rec.DatabaseSpecific) > 0 && json.Unmarshal(rec.DatabaseSpecific, &db) == nil {
		switch db.Confidence {
		case "low", "medium", "high":
			f.Confidence = db.Confidence
		}
	}
	return f
}
