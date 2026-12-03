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
	idem     *idempotency
}

func newRouter(api MattermostAPI, service *Service, store *Store, notifier *Notifier) *mux.Router {
	h := &httpAPI{
		api:      api,
		service:  service,
		reminder: NewReminder(api, store, notifier, service),
		idem:     &idempotency{api: api, now: func() int64 { return service.now() }},
	}

	root := mux.NewRouter()
	root.Use(h.withRecovery)
	r := root.PathPrefix("/api/v1").Subrouter()
	r.Use(h.withAuth)
	r.Use(h.withIdempotency)

	r.HandleFunc("/channels/{channel_id}/todos", h.list).Methods(http.MethodGet)
	r.HandleFunc("/channels/{channel_id}/todos", h.create).Methods(http.MethodPost)
	r.HandleFunc("/channels/{channel_id}/batch", h.batch).Methods(http.MethodPost)
	r.HandleFunc("/channels/{channel_id}/todos/{todo_id}", h.update).Methods(http.MethodPatch)
	r.HandleFunc("/channels/{channel_id}/todos/{todo_id}", h.delete).Methods(http.MethodDelete)
	r.HandleFunc("/channels/{channel_id}/todos/{todo_id}/tree", h.tree).Methods(http.MethodGet)
	r.HandleFunc("/channels/{channel_id}/todos/{todo_id}/history", h.history).Methods(http.MethodGet)
	r.HandleFunc("/channels/{channel_id}/todos/{todo_id}/assign", h.assign).Methods(http.MethodPost)
	r.HandleFunc("/channels/{channel_id}/todos/{todo_id}/parent", h.setParent).Methods(http.MethodPost)
	r.HandleFunc("/channels/{channel_id}/todos/{todo_id}/status", h.setStatus).Methods(http.MethodPost)
	r.HandleFunc("/channels/{channel_id}/todos/{todo_id}/complete", h.complete).Methods(http.MethodPost)
	r.HandleFunc("/channels/{channel_id}/todos/{todo_id}/reopen", h.reopen).Methods(http.MethodPost)
	r.HandleFunc("/channels/{channel_id}/todos/{todo_id}/comments", h.comments).Methods(http.MethodGet)
	r.HandleFunc("/channels/{channel_id}/todos/{todo_id}/comments", h.addComment).Methods(http.MethodPost)
	r.HandleFunc("/channels/{channel_id}/todos/{todo_id}/comments/{comment_id}", h.deleteComment).Methods(http.MethodDelete)
	r.HandleFunc("/channels/{channel_id}/members", h.members).Methods(http.MethodGet)
	r.HandleFunc("/assigned", h.assigned).Methods(http.MethodGet)
	h.seriesRoutes(r)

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

// errorBody is the JSON of an error response.
type errorBody struct {
	Error     string    `json:"error"`
	Code      string    `json:"code,omitempty"`
	Operation *int      `json:"operation,omitempty"`
	Todo      *TodoView `json:"todo,omitempty"`
	// Series is the stored recurring series a conflict is about.
	Series *SeriesView `json:"series,omitempty"`
}

func (h *httpAPI) writeAPIError(w http.ResponseWriter, ae *apiError) {
	body := errorBody{Error: ae.Message, Code: ae.Code, Todo: ae.View, Series: ae.SeriesView}
	if ae.Operation >= 0 {
		op := ae.Operation
		body.Operation = &op
	}
	writeJSON(w, ae.Status, body)
}

// fail writes err as a response: its own status and message for an apiError, and a generic
// message (with the details logged) for anything else.
func (h *httpAPI) fail(w http.ResponseWriter, r *http.Request, err error) {
	if ae, ok := asAPIError(err); ok {
		h.writeAPIError(w, ae)
		return
	}
	if errors.Is(err, errStoreContention) {
		h.writeAPIError(w, &apiError{Status: http.StatusConflict, Code: codeBusy, Operation: -1, Message: err.Error()})
		return
	}
	h.api.LogError("Request failed", "method", r.Method, "url", r.URL.Path, "err", err.Error())
	writeError(w, http.StatusInternalServerError, "internal error")
}

// decode reads a JSON body into v; an empty body leaves v as it is. Unknown fields are refused:
// a misspelled "expected_revision" would otherwise turn the revision check off silently.
func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxRequestBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return badRequest("invalid request body: " + err.Error())
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return badRequest("invalid request body: unexpected data after the JSON value")
	}
	return nil
}

// revisions turns an optional expected_revision into the optional argument of the service.
func revisions(expected *int64) []int64 {
	if expected == nil {
		return nil
	}
	return []int64{*expected}
}

// respond writes v with status, or the error.
func (h *httpAPI) respond(w http.ResponseWriter, r *http.Request, status int, v any, err error) {
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, status, v)
}

func (h *httpAPI) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	channelID := mux.Vars(r)["channel_id"]
	if q.Has("series_id") {
		resp, err := h.service.SeriesInstances(userID(r), channelID, q.Get("series_id"))
		h.respond(w, r, http.StatusOK, resp, err)
		return
	}
	if q.Has("external_ref") || q.Has("post_id") {
		resp, err := h.service.Find(userID(r), channelID, q.Get("external_ref"), q.Get("post_id"))
		h.respond(w, r, http.StatusOK, resp, err)
		return
	}
	includeDone, _ := strconv.ParseBool(q.Get("include_done"))
	p, err := pageQuery(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	status := q.Get("status")
	if status == "" && (q.Has("limit") || q.Has("offset")) {
		h.fail(w, r, badRequest(`a page of the list needs "status": "active" or "closed"`))
		return
	}
	resp, err := h.service.ListView(userID(r), channelID, ListQuery{Status: status, IncludeDone: includeDone, Page: p})
	h.respond(w, r, http.StatusOK, resp, err)
}

func (h *httpAPI) create(w http.ResponseWriter, r *http.Request) {
	var req CreateRequest
	if err := decode(r, &req); err != nil {
		h.fail(w, r, err)
		return
	}
	todo, err := h.service.Create(userID(r), mux.Vars(r)["channel_id"], req)
	h.respond(w, r, http.StatusCreated, todo, err)
}

func (h *httpAPI) batch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Operations []Operation `json:"operations"`
	}
	if err := decode(r, &req); err != nil {
		h.fail(w, r, err)
		return
	}
	resp, err := h.service.Batch(userID(r), mux.Vars(r)["channel_id"], req.Operations)
	h.respond(w, r, http.StatusOK, resp, err)
}

func (h *httpAPI) update(w http.ResponseWriter, r *http.Request) {
	var req UpdateRequest
	if err := decode(r, &req); err != nil {
		h.fail(w, r, err)
		return
	}
	vars := mux.Vars(r)
	todo, err := h.service.Update(userID(r), vars["channel_id"], vars["todo_id"], req)
	h.respond(w, r, http.StatusOK, todo, err)
}

func (h *httpAPI) assign(w http.ResponseWriter, r *http.Request) {
	// A pointer, so that a body without the field is an error rather than an unassignment.
	var req struct {
		AssigneeID       *string `json:"assignee_id"`
		ExpectedRevision *int64  `json:"expected_revision"`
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
	todo, err := h.service.Assign(userID(r), vars["channel_id"], vars["todo_id"], *req.AssigneeID, revisions(req.ExpectedRevision)...)
	h.respond(w, r, http.StatusOK, todo, err)
}

func (h *httpAPI) setParent(w http.ResponseWriter, r *http.Request) {
	// A pointer, so that a body without the field is an error rather than a move to the top level.
	var req struct {
		ParentID         *string `json:"parent_id"`
		ExpectedRevision *int64  `json:"expected_revision"`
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
	todo, err := h.service.SetParent(userID(r), vars["channel_id"], vars["todo_id"], *req.ParentID, revisions(req.ExpectedRevision)...)
	h.respond(w, r, http.StatusOK, todo, err)
}

func (h *httpAPI) setStatus(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Status           string `json:"status"`
		BlockedReason    string `json:"blocked_reason"`
		ExpectedRevision *int64 `json:"expected_revision"`
	}
	if err := decode(r, &req); err != nil {
		h.fail(w, r, err)
		return
	}
	if req.Status == "" {
		h.fail(w, r, badRequest(`"status" is required`))
		return
	}
	vars := mux.Vars(r)
	todo, err := h.service.SetStatus(userID(r), vars["channel_id"], vars["todo_id"], req.Status, req.BlockedReason, revisions(req.ExpectedRevision)...)
	h.respond(w, r, http.StatusOK, todo, err)
}

// revisionBody reads the optional {"expected_revision": n} body of complete and reopen.
func revisionBody(r *http.Request) (*int64, error) {
	var req struct {
		ExpectedRevision *int64 `json:"expected_revision"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return req.ExpectedRevision, nil
}

func (h *httpAPI) complete(w http.ResponseWriter, r *http.Request) {
	expected, err := revisionBody(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	vars := mux.Vars(r)
	todo, err := h.service.Complete(userID(r), vars["channel_id"], vars["todo_id"], revisions(expected)...)
	h.respond(w, r, http.StatusOK, todo, err)
}

func (h *httpAPI) reopen(w http.ResponseWriter, r *http.Request) {
	expected, err := revisionBody(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	vars := mux.Vars(r)
	todo, err := h.service.Reopen(userID(r), vars["channel_id"], vars["todo_id"], revisions(expected)...)
	h.respond(w, r, http.StatusOK, todo, err)
}

func (h *httpAPI) delete(w http.ResponseWriter, r *http.Request) {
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
	if err := h.service.Delete(userID(r), vars["channel_id"], vars["todo_id"], revisions(expected)...); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *httpAPI) tree(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	resp, err := h.service.Tree(userID(r), vars["channel_id"], vars["todo_id"])
	h.respond(w, r, http.StatusOK, resp, err)
}

func (h *httpAPI) history(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	entries, err := h.service.History(userID(r), vars["channel_id"], vars["todo_id"])
	h.respond(w, r, http.StatusOK, map[string]any{"todo_id": vars["todo_id"], "entries": entries}, err)
}

func (h *httpAPI) members(w http.ResponseWriter, r *http.Request) {
	members, err := h.service.Members(userID(r), mux.Vars(r)["channel_id"], r.URL.Query().Get("term"))
	h.respond(w, r, http.StatusOK, members, err)
}

func (h *httpAPI) assigned(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	p, err := pageQuery(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	todos, err := h.service.Assigned(uid)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if r.URL.Query().Get("reminder") == "true" {
		offset, _ := strconv.Atoi(r.Header.Get("X-Timezone-Offset"))
		h.reminder.MaybeSend(uid, todos, offset)
	}
	from, to := p.bounds(len(todos))
	writeJSON(w, http.StatusOK, map[string]any{"todos": todos[from:to], "total": len(todos)})
}

// pageQuery reads the optional "limit" (1..MaxPageSize) and "offset" (≥ 0) of a paginated
// list. Without "limit" the page is everything from the offset on.
func pageQuery(r *http.Request) (page, error) {
	q := r.URL.Query()
	p := page{limit: -1}
	if q.Has("limit") {
		n, err := strconv.Atoi(q.Get("limit"))
		if err != nil || n < 1 || n > MaxPageSize {
			return p, badRequest(`"limit" must be a number from 1 to ` + strconv.Itoa(MaxPageSize))
		}
		p.limit = n
	}
	if q.Has("offset") {
		n, err := strconv.Atoi(q.Get("offset"))
		if err != nil || n < 0 {
			return p, badRequest(`"offset" must be a number, 0 or more`)
		}
		p.offset = n
	}
	return p, nil
}

func (h *httpAPI) comments(w http.ResponseWriter, r *http.Request) {
	p, err := pageQuery(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	vars := mux.Vars(r)
	resp, err := h.service.Comments(userID(r), vars["channel_id"], vars["todo_id"], p)
	h.respond(w, r, http.StatusOK, resp, err)
}

func (h *httpAPI) addComment(w http.ResponseWriter, r *http.Request) {
	var req AddCommentRequest
	if err := decode(r, &req); err != nil {
		h.fail(w, r, err)
		return
	}
	vars := mux.Vars(r)
	comment, err := h.service.AddComment(userID(r), vars["channel_id"], vars["todo_id"], req)
	h.respond(w, r, http.StatusCreated, comment, err)
}

func (h *httpAPI) deleteComment(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	if err := h.service.DeleteComment(userID(r), vars["channel_id"], vars["todo_id"], vars["comment_id"]); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
