package server

import (
	"encoding/json"
	"net/http"
	"strconv"
)

func (m *Manager) streamJobs(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	id, offset := query.Get("job"), 0
	if raw := query.Get("after"); raw != "" {
		var err error
		offset, err = strconv.Atoi(raw)
		if err != nil || offset < 0 {
			writeError(w, http.StatusBadRequest, "Posisi hasil tidak valid.")
			return
		}
	}

	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	encoder := json.NewEncoder(w)
	controller := http.NewResponseController(w)
	status, initial := "", true
	for r.Context().Err() == nil {
		batch, changed := m.nextBatch(id, offset, status, initial)
		if batch == nil {
			select {
			case <-r.Context().Done():
				return
			case <-changed:
			}
			continue
		}
		initial = false
		if batch.Job != nil {
			maskLeadPhones(batch.Job.Results)
			id, offset, status = batch.Job.ID, batch.Next, batch.Job.Status
		}
		if err := encoder.Encode(batch); err != nil {
			return
		}
		if err := controller.Flush(); err != nil {
			return
		}
	}
}
