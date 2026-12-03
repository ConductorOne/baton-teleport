package connector

import (
	"context"
	"testing"

	v2 "github.com/conductorone/baton-sdk/pb/c1/connector/v2"
	rs "github.com/conductorone/baton-sdk/pkg/types/resource"
	"github.com/gravitational/trace"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/structpb"
)

func accountInfo(t *testing.T, profile map[string]any) *v2.AccountInfo {
	t.Helper()

	p, err := structpb.NewStruct(profile)
	require.NoError(t, err)
	return &v2.AccountInfo{Profile: p}
}

func TestUserList(t *testing.T) {
	f := newFakeCluster(t)
	f.server.AddSSOUser("dave", []string{roleAccess})

	res, _, err := f.users.List(context.Background(), nil, rs.SyncOpAttrs{})
	require.NoError(t, err)
	require.Len(t, res, 3)

	byName := map[string]*v2.Resource{}
	for _, r := range res {
		byName[r.Id.Resource] = r
	}
	require.Contains(t, byName, userAlice)
	require.Contains(t, byName, userBob)
	require.Contains(t, byName, "dave")
	require.Equal(t, v2.Status_RESOURCE_STATUS_ENABLED, rs.GetStatus(byName[userAlice]).GetStatus())
}

func TestUserGet(t *testing.T) {
	f := newFakeCluster(t)
	ctx := context.Background()

	res, _, err := f.users.Get(ctx, &v2.ResourceId{ResourceType: userResourceType.Id, Resource: userAlice}, nil)
	require.NoError(t, err)
	require.Equal(t, userAlice, res.Id.Resource)

	_, _, err = f.users.Get(ctx, &v2.ResourceId{ResourceType: userResourceType.Id, Resource: "ghost"}, nil)
	require.Error(t, err)
	require.True(t, trace.IsNotFound(err))
}

func TestCreateAccountSeedsLoginsAndRole(t *testing.T) {
	f := newFakeCluster(t)

	resp, secrets, _, err := f.users.CreateAccount(
		context.Background(),
		accountInfo(t, map[string]any{"name": "jane-doe", "role": roleReviewer}),
		nil,
	)
	require.NoError(t, err)

	success, ok := resp.(*v2.CreateAccountResponse_SuccessResult)
	require.True(t, ok)
	require.Equal(t, "jane-doe", success.Resource.Id.Resource)

	require.Len(t, secrets, 1)
	require.Equal(t, "password_configuration_link", secrets[0].Name)
	require.Contains(t, string(secrets[0].Bytes), "/web/invite/")

	roles, logins := f.user(t, "jane-doe")
	require.Equal(t, []string{roleReviewer}, roles)
	require.Equal(t, []string{"jane-doe"}, logins)
}

func TestCreateAccountDefaultsToAccessRole(t *testing.T) {
	f := newFakeCluster(t)

	_, _, _, err := f.users.CreateAccount(context.Background(), accountInfo(t, map[string]any{"name": "jane-doe"}), nil)
	require.NoError(t, err)

	roles, logins := f.user(t, "jane-doe")
	require.Equal(t, []string{roleAccess}, roles)
	require.Equal(t, []string{"jane-doe"}, logins)
}

func TestCreateAccountErrors(t *testing.T) {
	f := newFakeCluster(t)
	ctx := context.Background()

	t.Run("missing name", func(t *testing.T) {
		_, _, _, err := f.users.CreateAccount(ctx, accountInfo(t, map[string]any{}), nil)
		require.ErrorContains(t, err, "missing required field: name")
	})

	t.Run("user already exists", func(t *testing.T) {
		_, _, _, err := f.users.CreateAccount(ctx, accountInfo(t, map[string]any{"name": userAlice}), nil)
		require.Error(t, err)
		require.True(t, trace.IsAlreadyExists(err))
	})
}

func TestUserDelete(t *testing.T) {
	f := newFakeCluster(t)
	f.server.AddSSOUser("dave", []string{roleAccess})
	ctx := context.Background()

	_, err := f.users.Delete(ctx, &v2.ResourceId{ResourceType: userResourceType.Id, Resource: userAlice}, nil)
	require.NoError(t, err)
	_, ok := f.server.User(userAlice)
	require.False(t, ok)

	_, err = f.users.Delete(ctx, &v2.ResourceId{ResourceType: userResourceType.Id, Resource: "dave"}, nil)
	require.ErrorContains(t, err, "cannot delete federated")
	_, ok = f.server.User("dave")
	require.True(t, ok)

	_, err = f.users.Delete(ctx, &v2.ResourceId{ResourceType: userResourceType.Id, Resource: "ghost"}, nil)
	require.Error(t, err)
	require.True(t, trace.IsNotFound(err))
}
