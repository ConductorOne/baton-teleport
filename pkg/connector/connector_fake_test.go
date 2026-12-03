package connector

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	cfg "github.com/conductorone/baton-teleport/pkg/config"
	"github.com/conductorone/baton-teleport/pkg/teleportfake"
)

func TestNewConnectorValidatesAgainstFake(t *testing.T) {
	server := teleportfake.Start(t)
	ctx := context.Background()

	builder, _, err := New(ctx, &cfg.Teleport{
		TeleportProxyAddress: server.Addr(),
		TeleportKeyPath:      server.IdentityPath(),
	}, nil)
	require.NoError(t, err)

	c, ok := builder.(*Connector)
	require.True(t, ok)
	t.Cleanup(func() { _ = c.Close() })

	_, err = c.Validate(ctx)
	require.NoError(t, err)
}

func TestNewConnectorRequiresKey(t *testing.T) {
	_, _, err := New(context.Background(), &cfg.Teleport{TeleportProxyAddress: "127.0.0.1:1"}, nil)
	require.Error(t, err)
}
