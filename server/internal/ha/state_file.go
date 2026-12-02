package ha

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"intel-hub/internal/model"
)

// JSONStateRepo stores HAState atomically as JSON on local disk.
type JSONStateRepo struct {
	path string
}

// NewJSONStateRepo constructs a JSON-backed StateRepository.
func NewJSONStateRepo(path string) *JSONStateRepo {
	return &JSONStateRepo{path: path}
}

// Load returns persisted state or a clean healthy default when missing.
func (r *JSONStateRepo) Load() (model.HAState, error) {
	data, err := os.ReadFile(r.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return model.HAState{
				Phase:      model.PhaseHealthy,
				ActiveNode: "primary",
			}, nil
		}
		return model.HAState{}, err
	}
	var st model.HAState
	if err := json.Unmarshal(data, &st); err != nil {
		return model.HAState{}, err
	}
	if st.Phase == "" {
		st.Phase = model.PhaseHealthy
	}
	return st, nil
}

// Save atomically writes HAState using a temporary file and rename.
func (r *JSONStateRepo) Save(state model.HAState) error {
	if err := os.MkdirAll(filepath.Dir(r.path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	tmp := r.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, r.path)
}
