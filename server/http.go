package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"runtime/debug"
	"strconv"

	"github.com/gorilla/mux"
)

// maxRequestBody bounds the size of a request body.
const maxRequestBody = 1 << 20

type httpAPI struct {
	api      MattermostAPI
	service  *Service
	reminder *Reminder
}

func newRouter(api MattermostAPI, service *Service, store *Store, notifier *Notifier) *mux.Router {
	h := &httpAPI{api: api, service: service, reminder: NewReminder(api, store, notifier, service)}

	root := mux.NewRouter()
	root.Use(h.withRecovery)
	r := root.PathPrefix("/api/v1").Subrouter()
	r.Use(h.withAuth)

	r.HandleFunc("/channels/{channel_id}/todos", h.list).Methods(http.MethodGet)
	r.HandleFunc("/channels/{channel_id}/todos", h.create).Methods(http.MethodPost)
	r.HandleFunc("/channels/{channel_id}/todos/{todo_id}", h.update).Methods(http.MethodPatch)
	r.HandleFunc("/channels/{channel_id}/todos/{todo_id}", h.delete).Methods(http.MethodDelete)
	r.HandleFunc("/channels/{channel_id}/todos/{todo_id}/assign", h.assign).Methods(http.MethodPost)
	r.HandleFunc("/channels/{channel_id}/todos/{todo_id}/parent", h.setParent).Methods(http.MethodPost)
	r.HandleFunc("/channels/{channel_id}/todos/{todo_id}/complete", h.complete).Methods(http.MethodPost)
	r.HandleFunc("/channels/{channel_id}/todos/{todo_id}/reopen", h.reopen).Methods(http.MethodPost)
	r.HandleFunc("/channels/{channel_id}/members", h.members).Methods(http.MethodGet)
	r.HandleFunc("/assigned", h.assigned).Methods(http.MethodGet)

	root.NotFoundHandler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	})
	return root
}

func (h *httpAPI) withRecovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if x := recover(); x != nil {
				h.api.LogError("Recovered from a panic", "url", r.URL.String(), "error", x, "stack", string(debug.Stack()))
				writeError(w, http.StatusInternalServerError, "internal error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (h *httpAPI) withAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Mattermost-User-ID") == "" {
			writeError(w, http.StatusUnauthorized, "not authorized")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func userID(r *http.Request) string { return r.Header.Get("Mattermost-User-ID") }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// fail writes err as a response: its own status and message for an apiError, and a generic
// message (with the details logged) for anything else.
func (h *httpAPI) fail(w http.ResponseWriter, r *http.Request, err error) {
	if ae, ok := asAPIError(err); ok {
		writeError(w, ae.Status, ae.Message)
		return
	}
	if errors.Is(err, errStoreContention) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	h.api.LogError("Request failed", "method", r.Method, "url", r.URL.Path, "err", err.Error())
	writeError(w, http.StatusInternalServerError, "internal error")
}

func decode(r *http.Request, v any) error {
	body := http.MaxBytesReader(nil, r.Body, maxRequestBody)
	if err := json.NewDecoder(body).Decode(v); err != nil && !errors.Is(err, io.EOF) {
		return badRequest("invalid request body")
	}
	return nil
}

func (h *httpAPI) list(w http.ResponseWriter, r *http.Request) {
	includeDone, _ := strconv.ParseBool(r.URL.Query().Get("include_done"))
	resp, err := h.service.List(userID(r), mux.Vars(r)["channel_id"], includeDone)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *httpAPI) create(w http.ResponseWriter, r *http.Request) {
	var req CreateRequest
	if err := decode(r, &req); err != nil {
		h.fail(w, r, err)
		return
	}
	todo, err := h.service.Create(userID(r), mux.Vars(r)["channel_id"], req)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, todo)
}

func (h *httpAPI) update(w http.ResponseWriter, r *http.Request) {
	var req UpdateRequest
	if err := decode(r, &req); err != nil {
		h.fail(w, r, err)
		return
	}
	vars := mux.Vars(r)
	todo, err := h.service.Update(userID(r), vars["channel_id"], vars["todo_id"], req)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, todo)
}

func (h *httpAPI) assign(w http.ResponseWriter, r *http.Request) {
	// A pointer, so that a body without the field is an error rather than an unassignment.
	var req struct {
		AssigneeID *string `json:"assignee_id"`
	}
	if err := decode(r, &req); err != nil {
		h.fail(w, r, err)
		return
	}
	if req.AssigneeID == nil {
		h.fail(w, r, badRequest(`"assignee_id" is required ("" to unassign)`))
		return
	}
	vars := mux.Vars(r)
	todo, err := h.service.Assign(userID(r), vars["channel_id"], vars["todo_id"], *req.AssigneeID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, todo)
}

func (h *httpAPI) setParent(w http.ResponseWriter, r *http.Request) {
	// A pointer, so that a body without the field is an error rather than a move to the top level.
	var req struct {
		ParentID *string `json:"parent_id"`
	}
	if err := decode(r, &req); err != nil {
		h.fail(w, r, err)
		return
	}
	if req.ParentID == nil {
		h.fail(w, r, badRequest(`"parent_id" is required ("" for a top-level todo)`))
		return
	}
	vars := mux.Vars(r)
	todo, err := h.service.SetParent(userID(r), vars["channel_id"], vars["todo_id"], *req.ParentID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, todo)
}

func (h *httpAPI) complete(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	todo, err := h.service.Complete(userID(r), vars["channel_id"], vars["todo_id"])
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, todo)
}

func (h *httpAPI) reopen(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	todo, err := h.service.Reopen(userID(r), vars["channel_id"], vars["todo_id"])
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, todo)
}

func (h *httpAPI) delete(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	if err := h.service.Delete(userID(r), vars["channel_id"], vars["todo_id"]); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *httpAPI) members(w http.ResponseWriter, r *http.Request) {
	members, err := h.service.Members(userID(r), mux.Vars(r)["channel_id"], r.URL.Query().Get("term"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, members)
}

func (h *httpAPI) assigned(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	todos, err := h.service.Assigned(uid)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if r.URL.Query().Get("reminder") == "true" {
		offset, _ := strconv.Atoi(r.Header.Get("X-Timezone-Offset"))
		h.reminder.MaybeSend(uid, todos, offset)
	}
	writeJSON(w, http.StatusOK, map[string]any{"todos": todos})
}
