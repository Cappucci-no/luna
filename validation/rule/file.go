package rule

import (
	"path"
	"slices"
	"strings"

	"github.com/Cappucci-no/luna/validation"
)

var (
	// File requires the field to hold a validation.File.
	File = upload("file", func(validation.File) bool { return true }, nil)

	// Image requires a validation.File whose content type is JPEG, PNG, GIF, BMP, or WebP.
	Image = upload("image", func(file validation.File) bool {
		return slices.Contains([]string{"image/jpeg", "image/png", "image/gif", "image/bmp", "image/webp"}, file.ContentType())
	}, nil)
)

// Mimes requires an uploaded file to match one of the given MIME types or extensions.
// MIME types may use a type/* wildcard; extension comparisons ignore case and treat jpeg as jpg.
//
//	rule.Field(&f.Avatar, rule.Mimes("png", "image/*"))
func Mimes(types ...string) validation.Rule {
	return upload("mimes", func(file validation.File) bool {
		extension := file.Extension()
		detected := file.ContentType()
		return slices.ContainsFunc(types, func(want string) bool {
			if strings.Contains(want, "/") {
				return matchesMIME(want, detected)
			}
			return sameExtension(want, extension)
		})
	}, map[string]string{"values": strings.Join(types, ", ")})
}

// Extensions requires an uploaded file whose name has one of the given extensions.
//
//	rule.Field(&f.Avatar, rule.Extensions("png", "jpg"))
func Extensions(extensions ...string) validation.Rule {
	return upload("extensions", func(file validation.File) bool {
		extension := strings.TrimPrefix(path.Ext(file.Name()), ".")
		return extension != "" && slices.ContainsFunc(extensions, func(want string) bool {
			return strings.EqualFold(strings.TrimPrefix(want, "."), extension)
		})
	}, map[string]string{"values": strings.Join(extensions, ", ")})
}

// upload builds a Check that passes only when the field holds a validation.File accepted by passes.
func upload(name string, passes func(validation.File) bool, replace map[string]string) Check {
	return Check{
		name: name,
		passes: func(f validation.Field) bool {
			file, ok := f.File()
			return ok && passes(file)
		},
		replace: replace,
	}
}

// matchesMIME compares MIME types case-insensitively and supports type/* families.
func matchesMIME(want, detected string) bool {
	if detected == "" {
		return false
	}
	if family, ok := strings.CutSuffix(want, "/*"); ok {
		detectedFamily, _, hasSlash := strings.Cut(detected, "/")
		return hasSlash && family != "" && strings.EqualFold(detectedFamily, family)
	}
	return strings.EqualFold(detected, want)
}

// sameExtension compares extensions case-insensitively and treats jpeg as jpg.
func sameExtension(a, b string) bool {
	normalize := func(extension string) string {
		extension = strings.ToLower(strings.TrimPrefix(extension, "."))
		if extension == "jpeg" {
			return "jpg"
		}
		return extension
	}
	a, b = normalize(a), normalize(b)
	return a != "" && a == b
}
