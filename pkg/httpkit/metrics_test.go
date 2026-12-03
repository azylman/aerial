package httpkit

import (
	"fmt"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
)

func TestRegisterCollector(t *testing.T) {
	name := fmt.Sprintf("test_httpkit_reg_%d", time.Now().UnixNano())
	c := prometheus.NewCounter(prometheus.CounterOpts{
		Name: name,
		Help: "Test counter for RegisterCollector",
	})

	// First registration should succeed.
	RegisterCollector(c)

	// Second registration of identical collector returns AlreadyRegisteredError and does not panic.
	RegisterCollector(c)

	// Conflicting registration with different Help descriptor must panic.
	conflicting := prometheus.NewCounter(prometheus.CounterOpts{
		Name: name,
		Help: "Conflicting help text provoking error",
	})
	require.Panics(t, func() { RegisterCollector(conflicting) }, "expected panic on conflicting collector registration, got none")
}
