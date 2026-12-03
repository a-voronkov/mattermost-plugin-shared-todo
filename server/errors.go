package main

import (
	"errors"
	"net/http"
)

// Machine-readable codes of errors a caller is expected to handle.
const (
	// codeRevisionMismatch: the todo changed since the caller saw it (expected_revision).
	codeRevisionMismatch = "revision_mismatch"
	// codeExternalRefExists: another todo of the channel already has this external_ref.
	codeExternalRefExists = "external_ref_exists"
	// codeIdempotencyKeyReused: the Idempotency-Key was used with a different request.
	codeIdempotencyKeyReused = "idempotency_key_reused"
	// codeInProgress: a request with the same Idempotency-Key is still running.
	codeInProgress = "in_progress"
	// codeBusy: concurrent writers kept the request from being stored; nothing was changed and
	// the same request may simply be retried.
	codeBusy = "busy"
	// codeTooManyComments: the todo already has MaxCommentsPerTodo comments.
	codeTooManyComments = "too_many_comments"
	// codeTooManySeries: the channel already has MaxSeriesPerChannel recurring series.
	codeTooManySeries = "too_many_series"
	// codePreviousActive: a recurring series' last instance is still active.
	codePreviousActive = "previous_active"
)

// apiError is an error with an HTTP status that is safe to show to the user.
type apiError struct {
	Status  int
	Message string
	// Code identifies errors a caller may handle (see the code* constants); "" otherwise.
	Code string
	// Operation is the index of the batch operation that failed, or -1.
	Operation int
	// todo is the stored todo the error is about (revision_mismatch, external_ref_exists); the
	// service renders it for the caller as View.
	todo *Todo
	View *TodoView
	// series is the stored series the error is about (revision_mismatch of a series); the
	// service renders it for the caller as SeriesView.
	series     *Series
	SeriesView *SeriesView
}

func (e *apiError) Error() string {
	return e.Message
}

func newAPIError(status int, msg string) *apiError {
	return &apiError{Status: status, Message: msg, Operation: -1}
}

func badRequest(msg string) error {
	return newAPIError(http.StatusBadRequest, msg)
}

func forbidden(msg string) error {
	return newAPIError(http.StatusForbidden, msg)
}

func notFound(msg string) error {
	return newAPIError(http.StatusNotFound, msg)
}

func conflict(msg string) error {
	return newAPIError(http.StatusConflict, msg)
}

// conflictAbout is a conflict with a code, about a stored todo the caller should see.
func conflictAbout(code, msg string, todo *Todo) error {
	e := newAPIError(http.StatusConflict, msg)
	e.Code = code
	e.todo = todo.Clone()
	return e
}

// atOperation marks err, if it is an apiError, as caused by the batch operation at index i.
func atOperation(i int, err error) error {
	if ae, ok := asAPIError(err); ok && ae.Operation < 0 {
		c := *ae
		c.Operation = i
		return &c
	}
	return err
}

// asAPIError returns the apiError wrapped in err, if any.
func asAPIError(err error) (*apiError, bool) {
	var ae *apiError
	if errors.As(err, &ae) {
		return ae, true
	}
	return nil, false
}
