package connector

import (
	"context"
	"testing"
	"time"

	"github.com/gravitational/teleport/api/types"
	"github.com/stretchr/testify/require"

	"github.com/conductorone/baton-teleport/pkg/client"
	"github.com/conductorone/baton-teleport/pkg/teleportfake"
)

type clusterLoginAPI struct {
	*client.TeleportClient
	updateCalls       int
	beforeFirstUpdate func(ctx context.Context)
}

func (c *clusterLoginAPI) GetCurrentUser(context.Context) (types.User, error) {
	return types.NewUser("connector-svc")
}

func (c *clusterLoginAPI) UpdateUser(ctx context.Context, user types.User) (types.User, error) {
	c.updateCalls++
	if c.updateCalls == 1 && c.beforeFirstUpdate != nil {
		c.beforeFirstUpdate(ctx)
	}
	return c.TeleportClient.UpdateUser(ctx, user)
}

type loginClusterEnv struct {
	api  *clusterLoginAPI
	la   *lockActions
	user string
}

func newLoginClusterEnv(t *testing.T) *loginClusterEnv {
	cluster := teleportfake.NewCluster(t)
	cluster.RequireFake(t, "login actions are exercised against the fake only")
	user := cluster.CreateUser(t, "login-user", []string{"access"}, map[string][]string{
		"logins":           {"root"},
		"kubernetes_users": {"kube"},
	})
	api := &clusterLoginAPI{TeleportClient: cluster.Client}
	return &loginClusterEnv{api: api, la: &lockActions{api: api, now: time.Now}, user: user}
}

func (e *loginClusterEnv) stored(t *testing.T) types.User {
	u, err := e.api.GetUser(context.Background(), e.user, false)
	require.NoError(t, err)
	return u
}

func TestLoginActionsAgainstFakeServer(t *testing.T) {
	ctx := context.Background()

	t.Run("add and remove", func(t *testing.T) {
		e := newLoginClusterEnv(t)
		args := newArgs(t, map[string]any{"user": e.user, "login": "ubuntu"})

		res, _, err := e.la.addUserLogin(ctx, args)
		require.NoError(t, err)
		requireApplied(t, res)
		require.True(t, res.GetFields()["changed"].GetBoolValue())
		require.Equal(t, []string{"root", "ubuntu"}, resultLogins(t, res))
		stored := e.stored(t)
		require.Equal(t, []string{"root", "ubuntu"}, stored.GetLogins())
		require.Equal(t, []string{"access"}, stored.GetRoles())
		require.Equal(t, []string{"kube"}, stored.GetTraits()["kubernetes_users"])

		res, _, err = e.la.removeUserLogin(ctx, args)
		require.NoError(t, err)
		requireApplied(t, res)
		require.True(t, res.GetFields()["changed"].GetBoolValue())
		stored = e.stored(t)
		require.Equal(t, []string{"root"}, stored.GetLogins())
		require.Equal(t, []string{"kube"}, stored.GetTraits()["kubernetes_users"])
	})

	t.Run("idempotent no-op keeps revision", func(t *testing.T) {
		e := newLoginClusterEnv(t)
		before := e.stored(t).GetRevision()
		require.NotEmpty(t, before)

		res, _, err := e.la.addUserLogin(ctx, newArgs(t, map[string]any{"user": e.user, "login": "root"}))
		require.NoError(t, err)
		requireApplied(t, res)
		require.False(t, res.GetFields()["changed"].GetBoolValue())
		res, _, err = e.la.removeUserLogin(ctx, newArgs(t, map[string]any{"user": e.user, "login": "absent"}))
		require.NoError(t, err)
		requireApplied(t, res)
		require.False(t, res.GetFields()["changed"].GetBoolValue())

		require.Zero(t, e.api.updateCalls)
		require.Equal(t, before, e.stored(t).GetRevision())
	})

	t.Run("retry after concurrent update", func(t *testing.T) {
		e := newLoginClusterEnv(t)
		e.api.beforeFirstUpdate = func(ctx context.Context) {
			other := e.stored(t)
			other.SetLogins(append(other.GetLogins(), "other"))
			_, err := e.api.TeleportClient.UpdateUser(ctx, other)
			require.NoError(t, err)
		}

		res, _, err := e.la.addUserLogin(ctx, newArgs(t, map[string]any{"user": e.user, "login": "ubuntu"}))
		require.NoError(t, err)
		require.Equal(t, 2, e.api.updateCalls)
		require.True(t, res.GetFields()["changed"].GetBoolValue())
		require.ElementsMatch(t, []string{"root", "other", "ubuntu"}, e.stored(t).GetLogins())
	})

	t.Run("user not found", func(t *testing.T) {
		e := newLoginClusterEnv(t)
		_, _, err := e.la.addUserLogin(ctx, newArgs(t, map[string]any{"user": "ghost", "login": "root"}))
		require.ErrorContains(t, err, `user "ghost" not found`)
		require.Zero(t, e.api.updateCalls)
	})
}
