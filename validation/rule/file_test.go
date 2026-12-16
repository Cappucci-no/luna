package rule_test

import (
	"context"
	"testing"

	"github.com/Cappucci-no/luna/validation"
	"github.com/Cappucci-no/luna/validation/rule"
)

// upload is a validation.File carrying the fields the file rules inspect.
type upload struct {
	name        string
	size        int64
	contentType string
	extension   string
}

func (u upload) Name() string        { return u.name }
func (u upload) Size() int64         { return u.size }
func (u upload) ContentType() string { return u.contentType }
func (u upload) Extension() string   { return u.extension }

// uploadForm holds the file field the rules inspect.
type uploadForm struct {
	Avatar validation.File `json:"avatar"`
}

func TestFileRules(t *testing.T) {
	png := upload{name: "avatar.png", size: 1024, contentType: "image/png", extension: "png"}
	script := upload{name: "run.sh", size: 64, contentType: "text/x-shellscript", extension: "sh"}

	for _, test := range []struct {
		name  string
		file  upload
		rules []validation.Rule
		fails bool
	}{
		{"file accepts anything", png, []validation.Rule{rule.File}, false},
		{"image accepts png", png, []validation.Rule{rule.File, rule.Image}, false},
		{"image rejects script", script, []validation.Rule{rule.File, rule.Image}, true},
		{"mimes by family", png, []validation.Rule{rule.Mimes("image/*")}, false},
		{"mimes by extension", png, []validation.Rule{rule.Mimes("png")}, false},
		{"mimes rejects", script, []validation.Rule{rule.Mimes("image/*")}, true},
		{"extensions pass", png, []validation.Rule{rule.Extensions("png", "jpg")}, false},
		{"extensions fail", script, []validation.Rule{rule.Extensions("png", "jpg")}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			form := uploadForm{Avatar: test.file}
			errs, err := validation.Validate(context.Background(), &form, rule.Field(&form.Avatar, test.rules...))
			if err != nil {
				t.Fatalf("hard error: %v", err)
			}
			if errs.Any() != test.fails {
				t.Fatalf("errors = %v, want fails = %v", errs, test.fails)
			}
		})
	}
}
