package installation

import "agora/connector/internal/v3fake"

// served: a name check written in the old dialect, as the server answers it.
func served(rep map[string]any) map[string]any {
	out, _ := v3fake.Fixture("POST /api/v3/enroll/installation/verify", rep).(map[string]any)
	return out
}
