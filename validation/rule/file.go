package rule

import (
	"path"
	"slices"
	"strings"

	"github.com/Cappucci-no/luna/validation"
)

// File requires the field to be an uploaded validation.File.
var File = upload("file", func(validation.File) bool { return true }, nil)

// Image requires an uploaded JPEG, PNG, GIF, BMP, or WebP file detected from the
// contents.
var Image = upload("image", func(file validation.File) bool {
	return slices.Contains([]string{"image/jpeg", "image/png", "image/gif", "image/bmp", "image/webp"}, file.ContentType())
}, nil)

// Mimes requires an uploaded file whose content-detected format matches one of
// types. Each entry may be a file extension such as "pdf", a MIME type such as
// "application/pdf", or a wildcard family such as "video/*".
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

// Extensions requires an uploaded file whose client-supplied filename ends with
// one of extensions. Clients control filenames, so combine with Mimes when the
// actual format matters.
func Extensions(extensions ...string) validation.Rule {
	return upload("extensions", func(file validation.File) bool {
		extension := strings.TrimPrefix(path.Ext(file.Name()), ".")
		return extension != "" && slices.ContainsFunc(extensions, func(want string) bool {
			return strings.EqualFold(strings.TrimPrefix(want, "."), extension)
		})
	}, map[string]string{"values": strings.Join(extensions, ", ")})
}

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
