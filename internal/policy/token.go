package policy

import (
	"crypto/sha256"
	"strings"
)

const (
	TokenPrefix             = "olgw_"
	TokenRandomBytes        = 32
	tokenPrefixDisplayChars = 8
	minPrefixExtractLen     = len(TokenPrefix) + 16
)

func HashToken(token string) [sha256.Size]byte {
	return sha256.Sum256([]byte(token))
}

func ExtractTokenPrefix(token string) string {
	if !strings.HasPrefix(token, TokenPrefix) || len(token) < minPrefixExtractLen {
		return ""
	}
	return token[:len(TokenPrefix)+tokenPrefixDisplayChars]
}
