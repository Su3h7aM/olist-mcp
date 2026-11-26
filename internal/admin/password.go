package admin

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

const (
	passwordMemory   = 19 * 1024
	passwordPasses   = 2
	passwordLanes    = 1
	passwordSalt     = 16
	passwordKey      = 32
	MaxPasswordBytes = 1024
)

var (
	errPasswordPolicy = errors.New("password must contain at least 15 characters and at most 1024 bytes")
	passwordPrefix    = fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$", argon2.Version, passwordMemory, passwordPasses, passwordLanes)
)

func passwordHash(password []byte) (string, error) {
	if len(password) > MaxPasswordBytes || !utf8.Valid(password) || utf8.RuneCount(password) < 15 {
		return "", errPasswordPolicy
	}
	salt := make([]byte, passwordSalt)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	encoding := base64.RawStdEncoding
	return passwordPrefix + encoding.EncodeToString(salt) + "$" + encoding.EncodeToString(derivePassword(password, salt)), nil
}

func checkPassword(encoded string, password []byte) bool {
	parts, prefixOK := strings.CutPrefix(encoded, passwordPrefix)
	saltText, keyText, separated := strings.Cut(parts, "$")
	salt, saltErr := base64.RawStdEncoding.DecodeString(saltText)
	key, keyErr := base64.RawStdEncoding.DecodeString(keyText)
	valid := prefixOK && separated && saltErr == nil && keyErr == nil && len(salt) == passwordSalt && len(key) == passwordKey
	if !valid {
		salt = make([]byte, passwordSalt)
		key = make([]byte, passwordKey)
	}
	if len(password) > MaxPasswordBytes {
		password = nil
		valid = false
	}
	return subtle.ConstantTimeCompare(derivePassword(password, salt), key) == 1 && valid
}

func derivePassword(password, salt []byte) []byte {
	return argon2.IDKey(password, salt, passwordPasses, passwordMemory, passwordLanes, passwordKey)
}
