// Package replicaread reads account-scoped Olist records from the local replica.
// Page and Record use the same detail projection and never fetch upstream.
// The completed depositos, categorias/todas, servicos and crm/estagios
// projections emit unavailable documented fields as null, absent nested
// objects as null, and empty arrays as []. Other projections remain incomplete
// and do not yet consistently follow these rules or the documented schemas.
package replicaread
