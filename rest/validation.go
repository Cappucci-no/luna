package rest

import (
	"github.com/Cappucci-no/luna/validation"
)

// ValidateInto binds the request body into dst and then validates it with dst's
// Rules method when present. A binding error is returned as-is (typically a 4xx
// HTTP error). A validation failure returns validation.Errors, which the default
// error handler renders as 422 with a {"message","errors"} body.
//
//	var input CreateUser
//	if err := c.Req.ValidateInto(&input); err != nil {
//		return err
//	}
func (r *Request) ValidateInto(dst any) error {
	if err := r.BindInto(dst); err != nil {
		return err
	}

	failed, err := validation.Validator{}.Validate(r.Context(), validation.Input{Target: dst})
	if err != nil {
		return err
	}

	if failed.Any() {
		return failed
	}

	return nil
}

// Validate binds the request body into a new T and validates it with T's Rules
// method when present. It returns the zero value of T alongside any error.
//
//	input, err := c.Req.Validate[CreateUser]()
//	if err != nil {
//		return err
//	}
func (r *Request) Validate[T any]() (T, error) {
	return bindAs[T](r.ValidateInto)
}
