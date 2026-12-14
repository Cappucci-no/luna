package rule_test

import (
	"context"
	"testing"
	"time"

	"github.com/Cappucci-no/luna/validation"
	"github.com/Cappucci-no/luna/validation/rule"
)

type datedForm struct {
	Start string `json:"start"`
	End   string `json:"end"`
	TZ    string `json:"tz"`
}

func TestDateAndTime(t *testing.T) {
	f := &datedForm{Start: "2026-02-28"}
	if errs, _ := validation.Validate(context.Background(), f, rule.Field(&f.Start, rule.Date)); errs.Any() {
		t.Fatalf("valid date rejected: %v", errs)
	}
	f.Start = "2026-13-01"
	if errs, _ := validation.Validate(context.Background(), f, rule.Field(&f.Start, rule.Date)); !errs.Any() {
		t.Fatal("invalid calendar date accepted")
	}

	f.Start = "2026-02-28T09:30:00Z"
	if errs, _ := validation.Validate(context.Background(), f, rule.Field(&f.Start, rule.DateTime)); errs.Any() {
		t.Fatalf("valid timestamp rejected: %v", errs)
	}
	f.Start = "2026-02-28"
	if errs, _ := validation.Validate(context.Background(), f, rule.Field(&f.Start, rule.DateTime)); !errs.Any() {
		t.Fatal("date accepted as datetime")
	}

	f.TZ = "America/Chicago"
	if errs, _ := validation.Validate(context.Background(), f, rule.Field(&f.TZ, rule.Timezone)); errs.Any() {
		t.Fatalf("valid timezone rejected: %v", errs)
	}
	f.TZ = "Not/AZone"
	if errs, _ := validation.Validate(context.Background(), f, rule.Field(&f.TZ, rule.Timezone)); !errs.Any() {
		t.Fatal("invalid timezone accepted")
	}
}

func TestDateFormatLayout(t *testing.T) {
	f := &datedForm{Start: "29/02/2024"}
	if errs, _ := validation.Validate(context.Background(), f, rule.Field(&f.Start, rule.DateFormat("02/01/2006"))); errs.Any() {
		t.Fatalf("valid layout rejected: %v", errs)
	}
	f.Start = "1/02/2024"
	if errs, _ := validation.Validate(context.Background(), f, rule.Field(&f.Start, rule.DateFormat("02/01/2006"))); !errs.Any() {
		t.Fatalf("non-exact layout accepted: %v", errs)
	}
}

func TestAfterFieldComparison(t *testing.T) {
	f := &datedForm{Start: "2026-01-10", End: "2026-01-01"}
	_, err := validation.Validate(context.Background(), f, rule.Field(&f.End, rule.After(&f.Start)))
	if err != nil {
		t.Fatal(err)
	}
	// End before Start should fail.
	f.End = "2026-01-05"
	errs, _ := validation.Validate(context.Background(), f, rule.Field(&f.End, rule.After(&f.Start)))
	if !errs.Any() {
		t.Fatal("end before start accepted")
	}
}

func TestAfterFixedTime(t *testing.T) {
	limit := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	f := &datedForm{End: "2026-06-01T00:00:00Z"}
	if errs, _ := validation.Validate(context.Background(), f, rule.Field(&f.End, rule.After(limit))); errs.Any() {
		t.Fatalf("after fixed rejected: %v", errs)
	}
}

type pwForm struct {
	Password string `json:"password"`
}

func TestPasswordRule(t *testing.T) {
	f := &pwForm{Password: "short"}
	if errs, _ := validation.Validate(context.Background(), f, rule.Field(&f.Password, rule.Password)); !errs.Any() {
		t.Fatal("short password accepted")
	}
	f.Password = "longenough"
	if errs, _ := validation.Validate(context.Background(), f, rule.Field(&f.Password, rule.Password)); errs.Any() {
		t.Fatalf("default password rejected: %v", errs)
	}
	f.Password = "alllowercase"
	if errs, _ := validation.Validate(context.Background(), f, rule.Field(&f.Password, rule.Password.MixedCase())); !errs.Any() {
		t.Fatal("missing mixed case accepted")
	}
	f.Password = "MixedCase123"
	if errs, _ := validation.Validate(context.Background(), f, rule.Field(&f.Password, rule.Password.MixedCase().Numbers().Min(8))); errs.Any() {
		t.Fatalf("strong password rejected: %v", errs)
	}
}
