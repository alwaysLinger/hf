// Package domain contains the application-facing contract, without infrastructure.
package domain

import "errors"

var (
	ErrConflict = errors.New("conflict")
	ErrInvalid  = errors.New("invalid")
	ErrMissing  = errors.New("not found")
)

type Lead struct {
	Tenant  string `json:"tenant"`
	ID      string `json:"id"`
	Title   string `json:"title"`
	State   string `json:"state"`
	Version int64  `json:"version"`
}
type Input struct {
	Tenant  string `json:"tenant"`
	ID      string `json:"id"`
	Title   string `json:"title"`
	Reason  string `json:"reason"`
	Version int64  `json:"version"`
}
type Rule func(Lead, Input) (string, error)
type Action struct {
	Name string
	Rule Rule
}
type Spec struct {
	CRUD    []string
	Actions []Action
}
