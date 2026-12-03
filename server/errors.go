package main

import (
	"errors"
	"net/http"
)

// apiError is an error with an HTTP status that is safe to show to the user.
type apiError struct {
	Status  int
	Message string
}

func (e *apiError) Error() string {
	return e.Message
}

func badRequest(msg string) error {
	return &apiError{Status: http.StatusBadRequest, Message: msg}
}

func forbidden(msg string) error {
	return &apiError{Status: http.StatusForbidden, Message: msg}
}

func notFound(msg string) error {
	return &apiError{Status: http.StatusNotFound, Message: msg}
}

func conflict(msg string) error {
	return &apiError{Status: http.StatusConflict, Message: msg}
}

// asAPIError returns the apiError wrapped in err, if any.
func asAPIError(err error) (*apiError, bool) {
	var ae *apiError
	if errors.As(err, &ae) {
		return ae, true
	}
	return nil, false
}
