package rest

import (
	"github.com/Cappucci-no/luna/validation"
)

// Validate binds the request body into a new T and then validates it with T's
// Rules method when present. A binding error is returned as-is (typically a
// 4xx HTTP error). A validation failure returns validation.Errors, which the
// default error handler renders as 422 with a {"message","errors"} body.
//
//	type CreateUser struct {
//		Name  string `json:"name"`
//		Email string `json:"email"`
//	}
//
//	func (f *CreateUser) Rules() validation.Rules {
//		return validation.For(f,
//			rule.Field(&f.Name, rule.Required),
//			rule.Field(&f.Email, rule.Required, rule.Email),
//		)
//	}
//
//	input, err := c.Req.Validate[CreateUser]()
func (r *Request) Validate[T any]() (T, error) {
	value, err := r.Bind[T]()
	if err != nil {
		return zero[T](), err
	}

	failed, err := validation.Validate(r.Context(), &value)
	if err != nil {
		return zero[T](), err
	}

	if failed.Any() {
		return zero[T](), failed
	}

	return value, nil
}

// zero returns the zero value of T for error returns.
func zero[T any]() T {
	var value T

	return value
}
