package pgutil

import (
	"time"

	"github.com/jackc/pgx/v5"
)

// defaultTLSMaxConnLifetime bounds connection lifetime when TLS is configured
// so pooled connections recycle onto rotated client certificates reloaded
// natively by pgx/v5.
const defaultTLSMaxConnLifetime = 30 * time.Minute

func hasTLSConfig(connCfg *pgx.ConnConfig) bool {
	if connCfg.TLSConfig != nil {
		return true
	}
	for _, fb := range connCfg.Fallbacks {
		if fb.TLSConfig != nil {
			return true
		}
	}
	return false
}
