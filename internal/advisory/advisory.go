// Package advisory holds the keys of the PostgreSQL advisory locks of the
// gateway. A two-key lock takes one of the spaces here as its first key, so
// that locks for different purposes never meet. Keep all keys in this file.
package advisory

const (
	// ReplicaAccount serializes the short replica writes of an account.
	ReplicaAccount int32 = 826
	// JobAccount lets one job lease run for each account. The session of the
	// lease holds it.
	JobAccount int32 = 827
	// TokenAccount serializes the writers of the token pair of an account.
	TokenAccount int32 = 7224
	// Migration serializes the schema migrations. It is a one-key lock.
	Migration int64 = 722418219051
)
