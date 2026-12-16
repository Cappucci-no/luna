package validation_test

import (
	"encoding/json"
	"testing"
)

func TestErrorsMarshalJSON(t *testing.T) {
	u := &storeUser{}
	errs := validate(t, u)
	data, err := json.Marshal(errs)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string][]string
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("invalid JSON %s: %v", data, err)
	}
	if len(decoded["name"]) == 0 || len(decoded["email"]) == 0 {
		t.Fatalf("missing fields: %s", data)
	}
}
