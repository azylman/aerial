package chaos

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNewNATSEventPublisher(t *testing.T) {
	t.Parallel()

	pub := NewNATSEventPublisher("nats://127.0.0.1:4222", "", "")
	require.NotNil(t, pub)

	custom := NewNATSEventPublisher("nats://127.0.0.1:4222", "CUSTOM_EVENTS", "custom")
	require.NotNil(t, custom)
}
