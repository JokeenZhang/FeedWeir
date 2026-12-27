package service

import (
	"errors"
	"fmt"
)

var (
	// ErrNotFound signals that the requested resource does not exist or is not owned by the caller.
	ErrNotFound = errors.New("not found")
	// ErrInvalidInput signals a client validation failure (maps to HTTP 400).
	ErrInvalidInput = errors.New("invalid input")
	// ErrConflict signals a uniqueness or state conflict (maps to HTTP 409).
	ErrConflict = errors.New("conflict")
	// ErrUnprocessable signals a semantically valid request that cannot be processed (maps to HTTP 422).
	ErrUnprocessable = errors.New("unprocessable")
)

type codedError struct {
	kind error
	msg  string
	err  error
}

func (e *codedError) Error() string {
	return e.msg
}

func (e *codedError) Unwrap() []error {
	if e.err != nil {
		return []error{e.kind, e.err}
	}
	return []error{e.kind}
}

func wrapMsg(kind error, msg string, err error) error {
	if msg == "" && err != nil {
		msg = err.Error()
	}
	return &codedError{kind: kind, msg: msg, err: err}
}

func invalidInput(msg string) error {
	return wrapMsg(ErrInvalidInput, msg, nil)
}

func notFound(msg string) error {
	return wrapMsg(ErrNotFound, msg, nil)
}

func conflict(msg string, err error) error {
	return wrapMsg(ErrConflict, msg, err)
}

func notFoundf(format string, args ...any) error {
	return wrapMsg(ErrNotFound, fmt.Sprintf(format, args...), nil)
}
