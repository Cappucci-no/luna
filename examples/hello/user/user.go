// Package user holds the user model and the domain errors returned by the
// example's HTTP handlers. Neither depends on Luna's HTTP types.
package user

import "errors"

var (
	ErrNotFound  = errors.New("user not found")
	ErrDuplicate = errors.New("user already exists")
)

type User struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}
