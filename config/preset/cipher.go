package preset

import (
	"fmt"
	"strings"
)

// Cipher identifies the AES encryption algorithm selected by [App.Cipher].
// The zero value is [AES256CBC].
type Cipher int

const (
	// AES256CBC selects AES-256 in CBC mode authenticated with HMAC-SHA256.
	AES256CBC Cipher = iota
	// AES128CBC selects AES-128 in CBC mode authenticated with HMAC-SHA256.
	AES128CBC
	// AES256GCM selects AES-256 in GCM authenticated encryption mode.
	AES256GCM
	// AES128GCM selects AES-128 in GCM authenticated encryption mode.
	AES128GCM
)

var cipherNames = map[Cipher]string{
	AES256CBC: "aes-256-cbc",
	AES128CBC: "aes-128-cbc",
	AES256GCM: "aes-256-gcm",
	AES128GCM: "aes-128-gcm",
}

// ParseCipher parses a cipher name such as "aes-256-gcm", ignoring case. It
// returns an error if name is not a supported cipher.
func ParseCipher(name string) (Cipher, error) {
	for c, n := range cipherNames {
		if strings.EqualFold(n, name) {
			return c, nil
		}
	}

	return 0, fmt.Errorf("config: the cipher %q isn't supported; supported ciphers are aes-128-cbc, aes-256-cbc, aes-128-gcm, and aes-256-gcm", name)
}

// String returns the cipher's uppercase name, such as "AES-256-CBC".
func (c Cipher) String() string {
	return strings.ToUpper(cipherNames[c])
}

// KeySize returns the required key length in bytes for c (16 for AES-128, 32
// for AES-256).
func (c Cipher) KeySize() int {
	if c == AES128CBC || c == AES128GCM {
		return 16
	}

	return 32
}

// UnmarshalText parses text as a cipher name using [ParseCipher] and stores the
// result in c.
func (c *Cipher) UnmarshalText(text []byte) error {
	parsed, err := ParseCipher(string(text))
	if err != nil {
		return err
	}
	*c = parsed

	return nil
}
