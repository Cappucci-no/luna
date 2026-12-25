package rule_test

import (
	"context"
	"testing"

	"github.com/Cappucci-no/luna/validation"
	"github.com/Cappucci-no/luna/validation/rule"
	"github.com/stretchr/testify/assert"
)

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

type uploadForm struct {
	Avatar validation.File `json:"avatar"`
}

func TestFileRules(t *testing.T) {
	png := upload{name: "avatar.png", size: 1024, contentType: "image/png", extension: "png"}
	jpeg := upload{name: "photo.jpeg", size: 2048, contentType: "image/jpeg", extension: "jpeg"}
	gif := upload{name: "anim.gif", contentType: "image/gif", extension: "gif"}
	bmp := upload{name: "bitmap.bmp", contentType: "image/bmp", extension: "bmp"}
	webp := upload{name: "photo.webp", contentType: "image/webp", extension: "webp"}
	pdf := upload{name: "report.pdf", contentType: "application/pdf", extension: "pdf"}
	script := upload{name: "run.sh", size: 64, contentType: "text/x-shellscript", extension: "sh"}
	svg := upload{name: "logo.svg", contentType: "image/svg+xml", extension: "svg"}
	nameless := upload{name: "README", contentType: "image/png", extension: "png"}
	archive := upload{name: "archive.tar.gz", contentType: "application/gzip", extension: "gz"}
	untyped := upload{name: "blob", extension: "png"}

	tests := []struct {
		name  string
		file  validation.File
		rules []validation.Rule
		fails bool
		want  string
	}{
		{"file accepts anything", png, []validation.Rule{rule.File}, false, ""},
		{"file accepts script", script, []validation.Rule{rule.File}, false, ""},
		{"image accepts png", png, []validation.Rule{rule.File, rule.Image}, false, ""},
		{"image accepts jpeg", jpeg, []validation.Rule{rule.Image}, false, ""},
		{"image accepts gif", gif, []validation.Rule{rule.Image}, false, ""},
		{"image accepts bmp", bmp, []validation.Rule{rule.Image}, false, ""},
		{"image accepts webp", webp, []validation.Rule{rule.Image}, false, ""},
		{"image rejects script", script, []validation.Rule{rule.File, rule.Image}, true, "The avatar field must be an image."},
		{"image rejects svg", svg, []validation.Rule{rule.Image}, true, "The avatar field must be an image."},
		{"mimes by family", png, []validation.Rule{rule.Mimes("image/*")}, false, ""},
		{"mimes by family is case-insensitive", png, []validation.Rule{rule.Mimes("IMAGE/*")}, false, ""},
		{"mimes by exact type", png, []validation.Rule{rule.Mimes("image/png")}, false, ""},
		{"mimes by exact type is case-insensitive", png, []validation.Rule{rule.Mimes("IMAGE/PNG")}, false, ""},
		{"mimes accepts later family", pdf, []validation.Rule{rule.Mimes("image/*", "application/*")}, false, ""},
		{"mimes by extension", png, []validation.Rule{rule.Mimes("png")}, false, ""},
		{"mimes extension treats jpeg as jpg", jpeg, []validation.Rule{rule.Mimes("jpg")}, false, ""},
		{"mimes extension ignores case and leading dot", png, []validation.Rule{rule.Mimes(".PNG")}, false, ""},
		{"mimes rejects script", script, []validation.Rule{rule.Mimes("image/*")}, true, "The avatar field must be a file of type: image/*."},
		{"mimes rejects mismatched exact type", png, []validation.Rule{rule.Mimes("image/jpeg")}, true, "The avatar field must be a file of type: image/jpeg."},
		{"mimes rejects missing detected type", untyped, []validation.Rule{rule.Mimes("image/*")}, true, "The avatar field must be a file of type: image/*."},
		{"mimes rejects empty type list", png, []validation.Rule{rule.Mimes()}, true, "The avatar field must be a file of type: ."},
		{"mimes rejects empty type name", png, []validation.Rule{rule.Mimes("")}, true, "The avatar field must be a file of type: ."},
		{"mimes rejects empty wildcard family", png, []validation.Rule{rule.Mimes("/*")}, true, "The avatar field must be a file of type: /*."},
		{"extensions pass", png, []validation.Rule{rule.Extensions("png", "jpg")}, false, ""},
		{"extensions ignore case and leading dot", jpeg, []validation.Rule{rule.Extensions(".png", ".JPEG")}, false, ""},
		{"extensions fail", script, []validation.Rule{rule.Extensions("png", "jpg")}, true, "The avatar field must have one of the following extensions: png, jpg."},
		{"extensions require a name suffix", nameless, []validation.Rule{rule.Extensions("png")}, true, "The avatar field must have one of the following extensions: png."},
		{"extensions inspect the final suffix", archive, []validation.Rule{rule.Extensions("tar")}, true, "The avatar field must have one of the following extensions: tar."},
		{"extensions accept the final suffix", archive, []validation.Rule{rule.Extensions("gz")}, false, ""},
		{"extensions do not alias jpeg", jpeg, []validation.Rule{rule.Extensions("jpg")}, true, "The avatar field must have one of the following extensions: jpg."},
		{"extensions reject empty list", png, []validation.Rule{rule.Extensions()}, true, "The avatar field must have one of the following extensions: ."},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := uploadForm{Avatar: test.file}
			errs := validate(t, &f, rule.Field(&f.Avatar, test.rules...))
			assert.Equal(t, test.fails, errs.Any(), "errors: %v", errs)
			if test.fails {
				assert.Equal(t, []string{test.want}, errs.Messages("avatar"))
			}
		})
	}
}

func TestUploadRulesRejectNonFilesAndSkipAbsentFields(t *testing.T) {
	tests := []struct {
		name string
		rule validation.Rule
	}{
		{"file", rule.File},
		{"image", rule.Image},
		{"mimes", rule.Mimes("image/*")},
		{"extensions", rule.Extensions("png")},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			failure := requireFailure(t, test.rule, validation.Field{Value: "avatar.png"})
			assert.NotEmpty(t, failure.Rule)
		})
	}

	err := rule.File.Validate(context.Background(), validation.Field{Value: "avatar.png"})
	failure := requireFailure(t, rule.File, validation.Field{Value: "avatar.png"})
	assert.Equal(t, "file", failure.Rule)
	assert.Error(t, err)

	f := uploadForm{}
	errs := validate(t, &f, rule.Field(&f.Avatar, rule.File, rule.Image, rule.Mimes("image/*"), rule.Extensions("png")))
	assert.False(t, errs.Any(), "errors: %v", errs)
}

func TestUploadFailureValues(t *testing.T) {
	script := upload{name: "run.sh", contentType: "text/x-shellscript", extension: "sh"}

	mimes := requireFailure(t, rule.Mimes("image/*", "application/pdf"), validation.Field{Value: script})
	assert.Equal(t, "mimes", mimes.Rule)
	assert.Equal(t, map[string]string{"values": "image/*, application/pdf"}, mimes.Replace)

	extensions := requireFailure(t, rule.Extensions("png", "jpg"), validation.Field{Value: script})
	assert.Equal(t, "extensions", extensions.Rule)
	assert.Equal(t, map[string]string{"values": "png, jpg"}, extensions.Replace)

	image := requireFailure(t, rule.Image, validation.Field{Value: script})
	assert.Equal(t, "image", image.Rule)
	assert.Nil(t, image.Replace)
}
