package config

type Activation struct {
	Status         string `json:"status"`
	SavedRevision  string `json:"saved_revision"`
	ActiveRevision string `json:"active_revision,omitempty"`
}

// ActivationFor reports only a confirmed serving revision as applied.
// Observing two different revisions does not prove which save was newest.
func ActivationFor(saved, serving string, verified bool) Activation {
	a := Activation{Status: "pending", SavedRevision: saved, ActiveRevision: serving}
	if verified && saved != "" && saved == serving {
		a.Status = "applied"
	}
	return a
}
