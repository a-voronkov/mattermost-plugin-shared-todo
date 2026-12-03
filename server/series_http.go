package main

import (
	"net/http"
	"strconv"

	"github.com/gorilla/mux"
)

// seriesRoutes registers the endpoints of recurring series (see DESIGN.md).
func (h *httpAPI) seriesRoutes(r *mux.Router) {
	r.HandleFunc("/channels/{channel_id}/recurring", h.listSeries).Methods(http.MethodGet)
	r.HandleFunc("/channels/{channel_id}/recurring", h.createSeries).Methods(http.MethodPost)
	r.HandleFunc("/channels/{channel_id}/recurring/{series_id}", h.getSeries).Methods(http.MethodGet)
	r.HandleFunc("/channels/{channel_id}/recurring/{series_id}", h.updateSeries).Methods(http.MethodPatch)
	r.HandleFunc("/channels/{channel_id}/recurring/{series_id}", h.deleteSeries).Methods(http.MethodDelete)
	r.HandleFunc("/channels/{channel_id}/recurring/{series_id}/pause", h.pauseSeries(true)).Methods(http.MethodPost)
	r.HandleFunc("/channels/{channel_id}/recurring/{series_id}/resume", h.pauseSeries(false)).Methods(http.MethodPost)
	r.HandleFunc("/channels/{channel_id}/recurring/{series_id}/run", h.runSeries).Methods(http.MethodPost)
	r.HandleFunc("/recurring/preview", h.previewSchedule).Methods(http.MethodPost)
}

func (h *httpAPI) listSeries(w http.ResponseWriter, r *http.Request) {
	resp, err := h.service.ListSeries(userID(r), mux.Vars(r)["channel_id"])
	h.respond(w, r, http.StatusOK, resp, err)
}

func (h *httpAPI) getSeries(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	resp, err := h.service.GetSeries(userID(r), vars["channel_id"], vars["series_id"])
	h.respond(w, r, http.StatusOK, resp, err)
}

func (h *httpAPI) createSeries(w http.ResponseWriter, r *http.Request) {
	var req CreateSeriesRequest
	if err := decode(r, &req); err != nil {
		h.fail(w, r, err)
		return
	}
	resp, err := h.service.CreateSeries(userID(r), mux.Vars(r)["channel_id"], req)
	h.respond(w, r, http.StatusCreated, resp, err)
}

func (h *httpAPI) updateSeries(w http.ResponseWriter, r *http.Request) {
	var req UpdateSeriesRequest
	if err := decode(r, &req); err != nil {
		h.fail(w, r, err)
		return
	}
	vars := mux.Vars(r)
	resp, err := h.service.UpdateSeries(userID(r), vars["channel_id"], vars["series_id"], req)
	h.respond(w, r, http.StatusOK, resp, err)
}

func (h *httpAPI) pauseSeries(paused bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		expected, err := revisionBody(r)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		vars := mux.Vars(r)
		resp, err := h.service.SetSeriesPaused(userID(r), vars["channel_id"], vars["series_id"], paused, revisions(expected)...)
		h.respond(w, r, http.StatusOK, resp, err)
	}
}

func (h *httpAPI) runSeries(w http.ResponseWriter, r *http.Request) {
	// No body: anything sent is a mistake worth reporting, not something to ignore.
	var req struct{}
	if err := decode(r, &req); err != nil {
		h.fail(w, r, err)
		return
	}
	vars := mux.Vars(r)
	resp, err := h.service.RunSeries(userID(r), vars["channel_id"], vars["series_id"])
	h.respond(w, r, http.StatusCreated, resp, err)
}

func (h *httpAPI) deleteSeries(w http.ResponseWriter, r *http.Request) {
	var expected *int64
	if raw := r.URL.Query().Get("expected_revision"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			h.fail(w, r, badRequest(`"expected_revision" must be a number`))
			return
		}
		expected = &n
	}
	vars := mux.Vars(r)
	if err := h.service.DeleteSeries(userID(r), vars["channel_id"], vars["series_id"], revisions(expected)...); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *httpAPI) previewSchedule(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Schedule *Schedule `json:"schedule"`
		Count    int       `json:"count"`
	}
	if err := decode(r, &req); err != nil {
		h.fail(w, r, err)
		return
	}
	if req.Schedule == nil {
		h.fail(w, r, badRequest(`"schedule" is required`))
		return
	}
	resp, err := h.service.PreviewSchedule(userID(r), *req.Schedule, req.Count)
	h.respond(w, r, http.StatusOK, resp, err)
}
