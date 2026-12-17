package council

import "high-council/internal/registry"

// UniqueKey is compared byte-for-byte inside one world.
type UniqueKey = registry.UniqueKey

// KeyedDomain supplies all uniqueness constraints for a version 5 result.
// Derive namespaces and ownership from the trusted plan. Return 1–16 distinct
// keys with nonblank UTF-8 fields of at most 1024 bytes each.
type KeyedDomain interface {
	VersionedDomain
	UniqueKeys(Task, string) ([]UniqueKey, error)
}
