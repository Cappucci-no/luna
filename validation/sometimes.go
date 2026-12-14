package validation

// Sometimes marks a field as validated only when it is present in the submitted
// input, so PATCH-style partial updates skip rules for omitted fields:
//
//	type UpdateUser struct {
//		Name validation.Sometimes[string] `json:"name"`
//	}
//
// When the request omits the field, its rules are skipped. When it sends the
// field, even with an empty string, rules run and Required still fails on a
// blank value.
type Sometimes[T any] struct {
	// Value is the decoded field value and is meaningful only when Present.
	Value T
	// Present reports whether the field appeared in the input.
	Present bool
}

// Get returns the value and whether it was present.
func (s Sometimes[T]) Get() (T, bool) { return s.Value, s.Present }
