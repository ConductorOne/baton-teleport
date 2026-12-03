package teleportfake_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/gravitational/teleport/api/types"
	"github.com/gravitational/trace"
	"github.com/stretchr/testify/require"

	"github.com/conductorone/baton-teleport/pkg/teleportfake"
)

func TestPing(t *testing.T) {
	c := teleportfake.Start(t).NewClient(t)

	resp, err := c.Ping(context.Background())
	require.NoError(t, err)
	require.NotEmpty(t, resp.ClusterName)
}

func TestGetUsersPaginates(t *testing.T) {
	s := teleportfake.Start(t)
	for i := range 250 {
		s.AddUser(fmt.Sprintf("user-%03d", i), []string{"access"}, nil)
	}

	users, err := s.NewClient(t).GetUsers(context.Background(), false)
	require.NoError(t, err)
	require.Len(t, users, 250)
}

func TestGetRolesPaginates(t *testing.T) {
	s := teleportfake.Start(t)
	for i := range 250 {
		s.AddRole(fmt.Sprintf("role-%03d", i), "")
	}

	roles, err := s.NewClient(t).GetRoles(context.Background())
	require.NoError(t, err)
	require.Len(t, roles, 250)
}

func TestUserCrudErrors(t *testing.T) {
	s := teleportfake.Start(t)
	c := s.NewClient(t)
	ctx := context.Background()

	_, err := c.GetUser(ctx, "ghost", false)
	require.True(t, trace.IsNotFound(err))

	user, err := types.NewUser("jane-doe")
	require.NoError(t, err)
	user.SetRoles([]string{"access"})
	userV2, ok := user.(*types.UserV2)
	require.True(t, ok)

	_, err = c.CreateUser(ctx, userV2)
	require.NoError(t, err)

	_, err = c.CreateUser(ctx, userV2)
	require.True(t, trace.IsAlreadyExists(err))

	require.NoError(t, c.DeleteUser(ctx, "jane-doe"))
	require.True(t, trace.IsNotFound(c.DeleteUser(ctx, "jane-doe")))

	_, err = c.UpdateUser(ctx, userV2)
	require.True(t, trace.IsNotFound(err))
}
