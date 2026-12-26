package settings

import (
	"encoding/json"

	"github.com/giovi321/panopticon/internal/config"
)

// DecodeProbeCheck reads one probes.checks row from its JSON object, with the
// field names of the config file, as a saved row is read.
func DecodeProbeCheck(raw json.RawMessage) (config.ProbeCheck, error) {
	m, err := decodeJSONObject(raw)
	if err != nil {
		return config.ProbeCheck{}, err
	}
	v, err := decodeAs[config.ProbeCheck](m)
	if err != nil {
		return config.ProbeCheck{}, err
	}
	return v.(config.ProbeCheck), nil
}
